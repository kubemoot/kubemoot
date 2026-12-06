/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package controller

import (
	"context"
	"fmt"
	"sort"
	"strings"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// The waiting reasons a container reports when it cannot start.
const (
	waitImagePullBackOff = "ImagePullBackOff"
	waitErrImagePull     = "ErrImagePull"
	waitCrashLoopBackOff = "CrashLoopBackOff"
)

// reasonPodUnschedulable is the PodScheduled condition's reason when no node can take the pod.
const reasonPodUnschedulable = "Unschedulable"

// stuckWaitingReasons are the reasons a container waits that mean it cannot start, as opposed to
// starting (ContainerCreating, PodInitializing).
var stuckWaitingReasons = map[string]bool{
	waitImagePullBackOff: true, waitErrImagePull: true, waitCrashLoopBackOff: true,
	"InvalidImageName": true, "CreateContainerConfigError": true, "CreateContainerError": true,
}

// podWaitingCause names why a pod does not start, from the state the cluster reports: a container
// waiting with a reason that means it is stuck ("container gateway is ImagePullBackOff"), or a pod no
// node can take ("pod p is Unschedulable: 0/3 nodes are available"). Empty when the pod is starting
// normally or running.
func podWaitingCause(pod *corev1.Pod) string {
	statuses := append(append([]corev1.ContainerStatus{}, pod.Status.InitContainerStatuses...), pod.Status.ContainerStatuses...)
	for _, cs := range statuses {
		if w := cs.State.Waiting; w != nil && stuckWaitingReasons[w.Reason] {
			return fmt.Sprintf("container %s is %s", cs.Name, w.Reason)
		}
	}
	return unschedulableCause(pod)
}

// unschedulableCause names a pod no node can take, with the scheduler's message; empty when it is scheduled.
func unschedulableCause(pod *corev1.Pod) string {
	for _, cond := range pod.Status.Conditions {
		if cond.Type == corev1.PodScheduled && cond.Status == corev1.ConditionFalse && cond.Reason == reasonPodUnschedulable {
			if cond.Message != "" {
				return fmt.Sprintf("pod %s is %s: %s", pod.Name, reasonPodUnschedulable, cond.Message)
			}
			return fmt.Sprintf("pod %s is %s", pod.Name, reasonPodUnschedulable)
		}
	}
	return ""
}

// workloadWaitingCause is the cause one of the workload's pods does not start, as the cluster reports
// it; the first by pod name when several wait. Empty when none waits for a reason.
func workloadWaitingCause(ctx context.Context, c client.Reader, namespace string, selector map[string]string) (string, error) {
	pods := &corev1.PodList{}
	if err := c.List(ctx, pods, client.InNamespace(namespace), client.MatchingLabels(selector)); err != nil {
		return "", err
	}
	sort.Slice(pods.Items, func(i, j int) bool { return pods.Items[i].Name < pods.Items[j].Name })
	for i := range pods.Items {
		if cause := podWaitingCause(&pods.Items[i]); cause != "" {
			return cause, nil
		}
	}
	return "", nil
}

// startingMessage is the message of a workload that is starting: "The door is starting.", and the
// cause its pods report when one waits for a reason. A failed read of the pods leaves the plain message.
func startingMessage(ctx context.Context, c client.Reader, what, namespace string, selector map[string]string) string {
	cause, err := workloadWaitingCause(ctx, c, namespace, selector)
	if err != nil || cause == "" {
		return "The " + what + " is starting."
	}
	return fmt.Sprintf("The %s is starting, but %s.", what, cause)
}

// mootWorkloadPodChanged passes a pod event of the install's own workloads only when the cause its
// pod waits for changed, so a Moot's status follows a pod that falls into ImagePullBackOff or leaves it
// without a reconcile on every pod status write.
func mootWorkloadPodChanged() predicate.Predicate {
	managed := func(o client.Object) bool { return o.GetLabels()[labelManagedBy] == managedByValue }
	cause := func(o client.Object) string {
		if pod, ok := o.(*corev1.Pod); ok {
			// the cause without the scheduler's message, which changes with the node count and is no new state
			return strings.SplitN(podWaitingCause(pod), ": ", 2)[0]
		}
		return ""
	}
	return predicate.Funcs{
		CreateFunc: func(e event.CreateEvent) bool { return managed(e.Object) && cause(e.Object) != "" },
		UpdateFunc: func(e event.UpdateEvent) bool {
			return managed(e.ObjectNew) && cause(e.ObjectOld) != cause(e.ObjectNew)
		},
		DeleteFunc:  func(e event.DeleteEvent) bool { return managed(e.Object) && cause(e.Object) != "" },
		GenericFunc: func(event.GenericEvent) bool { return false },
	}
}

// enqueueMootsOnPullSecret reconciles every Moot when a configured pull secret appears or changes in the
// operator's namespace, so a namespace gets the copy the moment its source exists.
func enqueueMootsOnPullSecret(c client.Reader, cache *ConfigCache) handler.EventHandler {
	return handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, obj client.Object) []reconcile.Request {
		if !secretIsConfiguredSource(cache, obj) {
			return nil
		}
		moots := &kubemootv1alpha1.MootList{}
		if err := c.List(ctx, moots); err != nil {
			return nil
		}
		reqs := make([]reconcile.Request, 0, len(moots.Items))
		for i := range moots.Items {
			reqs = append(reqs, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(&moots.Items[i])})
		}
		return reqs
	})
}
