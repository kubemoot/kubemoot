/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package controller

import (
	"context"
	"fmt"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// A pod that cannot start never fails: it waits, and a Job that waits is never counted as failed, so
// the retry backoff never applies and the build is stuck for as long as nothing changes (a Secret that
// is never made, an image that is never pulled, no node that fits). The operator looks at the pod's
// own state, and a pod that cannot start is a failed build with that reason, which enters the backoff;
// its Job is deleted so a later attempt makes a new one.
const (
	// unstartableGrace is how old a Pending pod must be before what it waits for counts as missing: an image
	// that cannot be pulled, a container that cannot be made, a Secret or ConfigMap that is not there. These do
	// not clear by waiting for a node. The
	// kubelet retries a mount and an image pull itself, and a Secret the operator is minting appears
	// within moments; the state decides, and the grace only keeps the first seconds of a start from
	// reading as a failure.
	unstartableGrace = 2 * time.Minute

	// unschedulableGrace is how long a pod must have been unschedulable before it counts as a failed build.
	// Unschedulable is the normal state while an autoscaler (cluster-autoscaler, Karpenter) adds a node,
	// which takes minutes, and a pod that is deleted and recreated every two minutes would restart that wait
	// and could keep the autoscaler from ever finishing. Thirty minutes outlasts any node coming up, and a Job
	// that no node will ever fit (a request larger than any node) still enters the backoff, which then spaces
	// the attempts. It is measured from when the pod became unschedulable, not from when it was made.
	unschedulableGrace = 30 * time.Minute

	// indexJobDeadline is the safety net for a Job that is active but makes no progress. It is never
	// what ends a pod that cannot start (the pod's state does); a Job past it fails with its reason.
	indexJobDeadlineSeconds int64 = 6 * 60 * 60
)

// unstartableWaitingReasons are the reasons a container waits that no amount of waiting will change.
var unstartableWaitingReasons = map[string]bool{
	"ErrImagePull": true, "ImagePullBackOff": true, "InvalidImageName": true, "ErrImageNeverPull": true,
	"CreateContainerConfigError": true, "CreateContainerError": true,
}

// unstartableReason says why the pods of a Job cannot start, "" when they can or are young enough
// that it is too early to say.
func (r *RAGSourceReconciler) unstartableReason(ctx context.Context, rs *kubemootv1alpha1.RAGSource, job *batchv1.Job, now time.Time) string {
	var pods corev1.PodList
	if err := r.List(ctx, &pods, client.InNamespace(rs.Namespace),
		client.MatchingLabels{labelRAGSource: rs.Name, labelComponent: componentIndexer}); err != nil {
		return ""
	}
	for i := range pods.Items {
		pod := &pods.Items[i]
		if pod.Labels["job-name"] != job.Name && pod.Labels["batch.kubernetes.io/job-name"] != job.Name {
			continue
		}
		if why := r.podCannotStart(ctx, pod, now); why != "" {
			return why
		}
	}
	return ""
}

// podCannotStart is the reason one Pending pod cannot start, in the order of what Kubernetes reports:
// no node fits, a container that cannot be made, an image that cannot be pulled, a Secret or ConfigMap
// the pod mounts that does not exist.
func (r *RAGSourceReconciler) podCannotStart(ctx context.Context, pod *corev1.Pod, now time.Time) string {
	if pod.Status.Phase != corev1.PodPending {
		return ""
	}
	if why := unschedulableFor(pod, now); why != "" {
		return why
	}
	if now.Sub(pod.CreationTimestamp.Time) < unstartableGrace {
		return ""
	}
	statuses := append(append([]corev1.ContainerStatus{}, pod.Status.InitContainerStatuses...), pod.Status.ContainerStatuses...)
	for _, cs := range statuses {
		if w := cs.State.Waiting; w != nil && unstartableWaitingReasons[w.Reason] {
			return fmt.Sprintf("container %s cannot start: %s: %s", cs.Name, w.Reason, w.Message)
		}
	}
	return r.missingMount(ctx, pod)
}

// unschedulableFor says that a pod has had no node that fits for longer than unschedulableGrace. A pod that
// is unschedulable for a shorter time is waiting for a node, which an autoscaler may be adding, and is left alone.
func unschedulableFor(pod *corev1.Pod, now time.Time) string {
	for _, c := range pod.Status.Conditions {
		if c.Type != corev1.PodScheduled || c.Status != corev1.ConditionFalse || c.Reason != corev1.PodReasonUnschedulable {
			continue
		}
		since := c.LastTransitionTime.Time
		if since.IsZero() {
			since = pod.CreationTimestamp.Time
		}
		if now.Sub(since) >= unschedulableGrace {
			return fmt.Sprintf("the pod has had no node that fits for %s: %s", now.Sub(since).Round(time.Minute), c.Message)
		}
	}
	return ""
}

// missingMount names a Secret or ConfigMap the pod needs and does not find. The pod waits in
// ContainerCreating with a FailedMount event, which is an event and not a state of the pod, so the
// pod's own spec is read: what it mounts or takes from the environment, and whether it exists.
func (r *RAGSourceReconciler) missingMount(ctx context.Context, pod *corev1.Pod) string {
	for _, v := range pod.Spec.Volumes {
		if why := r.missingVolumeSource(ctx, pod.Namespace, v); why != "" {
			return why
		}
	}
	for _, c := range append(append([]corev1.Container{}, pod.Spec.InitContainers...), pod.Spec.Containers...) {
		if why := r.missingEnvSecret(ctx, pod.Namespace, c); why != "" {
			return why
		}
	}
	return ""
}

// missingVolumeSource names the Secret or ConfigMap a volume mounts when it does not exist and is not optional.
func (r *RAGSourceReconciler) missingVolumeSource(ctx context.Context, namespace string, v corev1.Volume) string {
	if s := v.Secret; s != nil && !isOptional(s.Optional) && r.absent(ctx, namespace, s.SecretName, &corev1.Secret{}) {
		return fmt.Sprintf("secret %s is not found: the pod waits for it to be mounted", s.SecretName)
	}
	if cm := v.ConfigMap; cm != nil && !isOptional(cm.Optional) && r.absent(ctx, namespace, cm.Name, &corev1.ConfigMap{}) {
		return fmt.Sprintf("configmap %s is not found: the pod waits for it to be mounted", cm.Name)
	}
	return ""
}

// missingEnvSecret names the Secret a container takes a variable from when it does not exist and is not optional.
func (r *RAGSourceReconciler) missingEnvSecret(ctx context.Context, namespace string, c corev1.Container) string {
	for _, e := range c.Env {
		ref := e.ValueFrom
		if ref == nil || ref.SecretKeyRef == nil || isOptional(ref.SecretKeyRef.Optional) {
			continue
		}
		if r.absent(ctx, namespace, ref.SecretKeyRef.Name, &corev1.Secret{}) {
			return fmt.Sprintf("secret %s is not found: container %s needs it for %s", ref.SecretKeyRef.Name, c.Name, e.Name)
		}
	}
	return ""
}

func isOptional(optional *bool) bool { return optional != nil && *optional }

// absent reports whether the object does not exist; an error reading it says nothing.
func (r *RAGSourceReconciler) absent(ctx context.Context, namespace, name string, into client.Object) bool {
	return errors.IsNotFound(r.Get(ctx, types.NamespacedName{Namespace: namespace, Name: name}, into))
}

// supersedeUnstartable ends a running Job whose pods cannot start: the Job is deleted, the build is
// recorded as failed with the reason, and the next attempt waits out the backoff like any failed
// build. It reports handled when it did.
func (r *RAGSourceReconciler) supersedeUnstartable(ctx context.Context, rs *kubemootv1alpha1.RAGSource, job *batchv1.Job) (ctrl.Result, bool, error) {
	why := r.unstartableReason(ctx, rs, job, time.Now())
	if why == "" {
		return ctrl.Result{}, false, nil
	}
	logf.FromContext(ctx).Info("An indexing Job's pod cannot start: ending it as a failed build", "job", job.Name, "reason", why)
	rs.Status.LastJobName = job.Name
	r.deleteJobNamed(ctx, rs.Namespace, job.Name)
	res, err := r.handleJobFailure(ctx, rs, why)
	return res, true, err
}
