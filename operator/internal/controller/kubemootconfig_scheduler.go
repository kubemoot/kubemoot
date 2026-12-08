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
	"sort"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/predicate"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// The SchedulerAvailable condition of the KubemootConfig says whether the placement service
// can place a model call now. Every install runs the service; without it no agent places a
// call, so the state is reported once, here, and each Crew says so in CapacityAvailable.
const (
	// conditionTypeSchedulerAvailable is the KubemootConfig condition for the placement service.
	conditionTypeSchedulerAvailable = "SchedulerAvailable"
	// labelPlacementRole is the Pod label the placement service's leader sets on its own Pod and the
	// Service selects on. Every replica is Ready; only the leader carries the label.
	labelPlacementRole = "kubemoot.ai/placement-role"
	// placementRoleLeader is the value of labelPlacementRole on the leader.
	placementRoleLeader = "leader"
	// reasonPlacementServiceReady is True: a Ready placement service Pod carries the leader label,
	// so it is the one the Service routes to and it answers /placement/v1.
	reasonPlacementServiceReady = "PlacementServiceReady"
	// reasonPlacementServiceStaleLeaderLabel is True: more than one Ready Pod carries the leader label, so
	// the Service has more than one endpoint and some calls get 503 not_leader until the demoted Pod's
	// label is removed (the new leader removes it itself). The message names the Pods.
	reasonPlacementServiceStaleLeaderLabel = "PlacementServiceStaleLeaderLabel"
	// reasonPlacementServiceMissing is False: the install has no placement service Deployment.
	reasonPlacementServiceMissing = "PlacementServiceMissing"
	// reasonPlacementServiceNotReady is False: the Deployment exists and no replica is Ready.
	reasonPlacementServiceNotReady = "PlacementServiceNotReady"
	// reasonPlacementServiceUnobserved is Unknown: the Deployments could not be read.
	reasonPlacementServiceUnobserved = "PlacementServiceUnobserved"
	// reasonSchedulerUnavailable is the Crew's CapacityAvailable reason while the scheduler is not.
	reasonSchedulerUnavailable = "SchedulerUnavailable"
)

// schedulerCondition derives the SchedulerAvailable condition from the placement service
// Deployments and Pods the operator namespace holds. It reads state only: every replica is Ready
// when it is up, and the leader is the Ready Pod that carries the role label, so no timer and
// no request to the service is needed.
func schedulerCondition(deployments []appsv1.Deployment, pods []corev1.Pod, now metav1.Time) metav1.Condition {
	c := metav1.Condition{Type: conditionTypeSchedulerAvailable, LastTransitionTime: now}
	if len(deployments) == 0 {
		c.Status, c.Reason = metav1.ConditionFalse, reasonPlacementServiceMissing
		c.Message = "The install has no placement service Deployment, so no model call is placed"
		return c
	}
	var desired int32
	for i := range deployments {
		if r := deployments[i].Spec.Replicas; r != nil {
			desired += *r
		}
	}
	if names := readyLeaderNames(pods); len(names) > 1 {
		c.Status, c.Reason = metav1.ConditionTrue, reasonPlacementServiceStaleLeaderLabel
		c.Message = fmt.Sprintf("The placement service places model calls, but %d Ready Pods carry the leader label (%s): only one holds the lease, so some calls are answered 503 not_leader until the stale label is removed", len(names), strings.Join(names, ", "))
		return c
	}
	if len(readyLeaderNames(pods)) == 1 {
		c.Status, c.Reason = metav1.ConditionTrue, reasonPlacementServiceReady
		c.Message = "The placement service has a Ready leader and places model calls"
		return c
	}
	c.Status, c.Reason = metav1.ConditionFalse, reasonPlacementServiceNotReady
	c.Message = fmt.Sprintf("The placement service has no Ready leader (%d replicas wanted), so no model call is placed", desired)
	return c
}

// readyLeaderNames lists, sorted, the Ready Pods that carry the leader label.
func readyLeaderNames(pods []corev1.Pod) []string {
	var names []string
	for i := range pods {
		if pods[i].Labels[labelPlacementRole] == placementRoleLeader && podReady(&pods[i]) {
			names = append(names, pods[i].Name)
		}
	}
	sort.Strings(names)
	return names
}

// podReady reports whether the Pod's Ready condition is True and it is not being deleted.
func podReady(pod *corev1.Pod) bool {
	if pod.DeletionTimestamp != nil {
		return false
	}
	for _, c := range pod.Status.Conditions {
		if c.Type == corev1.PodReady {
			return c.Status == corev1.ConditionTrue
		}
	}
	return false
}

// unobservedScheduler is the condition when the Deployments cannot be read.
func unobservedScheduler(err error, now metav1.Time) metav1.Condition {
	return metav1.Condition{Type: conditionTypeSchedulerAvailable, Status: metav1.ConditionUnknown,
		Reason: reasonPlacementServiceUnobserved, LastTransitionTime: now,
		Message: fmt.Sprintf("The placement service could not be observed: %v", err)}
}

// observeScheduler reads the placement service Deployments of the operator's namespace.
// A read that fails returns the Unknown condition and the error, so the reconcile is retried with backoff.
func (r *KubemootConfigReconciler) observeScheduler(ctx context.Context, now metav1.Time) (metav1.Condition, error) {
	var list appsv1.DeploymentList
	err := r.List(ctx, &list, client.InNamespace(operatorNamespace()),
		client.MatchingLabels{labelComponent: componentPlacementService})
	if err != nil {
		return unobservedScheduler(err, now), err
	}
	var pods corev1.PodList
	err = r.List(ctx, &pods, client.InNamespace(operatorNamespace()),
		client.MatchingLabels{labelComponent: componentPlacementService, labelPlacementRole: placementRoleLeader})
	if err != nil {
		return unobservedScheduler(err, now), err
	}
	return schedulerCondition(list.Items, pods.Items, now), nil
}

// markScheduler records the SchedulerAvailable condition and reports whether the status changed.
func markScheduler(config *kubemootv1alpha1.KubemootConfig, c metav1.Condition) bool {
	return meta.SetStatusCondition(&config.Status.Conditions, c)
}

// schedulerUnavailableMessage is the message of the SchedulerAvailable condition when it is
// False, and false when the scheduler is available or not yet observed. Only an observed
// absence counts: an unknown state never makes a Crew say the scheduler is gone.
func (c *ConfigCache) schedulerUnavailableMessage() (string, bool) {
	if c == nil {
		return "", false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.config == nil {
		return "", false
	}
	cond := meta.FindStatusCondition(c.config.Status.Conditions, conditionTypeSchedulerAvailable)
	if cond == nil || cond.Status != metav1.ConditionFalse {
		return "", false
	}
	return cond.Message, true
}

// watchPlacementService re-observes the scheduler when a placement service Deployment appears,
// changes its ready replicas, or goes away.
func watchPlacementService() (client.Object, handler.EventHandler, predicate.Predicate) {
	isPlacement := func(o client.Object) bool { return o.GetLabels()[labelComponent] == componentPlacementService }
	return &appsv1.Deployment{}, handler.EnqueueRequestsFromMapFunc(defaultConfigRequest), predicate.Funcs{
		CreateFunc: func(e event.CreateEvent) bool { return isPlacement(e.Object) },
		DeleteFunc: func(e event.DeleteEvent) bool { return isPlacement(e.Object) },
		UpdateFunc: func(e event.UpdateEvent) bool { return isPlacement(e.ObjectNew) && schedulerStateChanged(e) },
	}
}

// watchPlacementPods re-observes the scheduler when a placement service Pod gains or loses the leader label,
// becomes Ready or not, or goes away.
func watchPlacementPods() (client.Object, handler.EventHandler, predicate.Predicate) {
	isPlacement := func(o client.Object) bool { return o.GetLabels()[labelComponent] == componentPlacementService }
	return &corev1.Pod{}, handler.EnqueueRequestsFromMapFunc(defaultConfigRequest), predicate.Funcs{
		CreateFunc: func(e event.CreateEvent) bool { return isPlacement(e.Object) },
		DeleteFunc: func(e event.DeleteEvent) bool { return isPlacement(e.Object) },
		UpdateFunc: func(e event.UpdateEvent) bool { return isPlacement(e.ObjectNew) && leaderStateChanged(e) },
	}
}

// leaderStateChanged reports whether a Pod update changes whether it is a Ready leader.
func leaderStateChanged(e event.UpdateEvent) bool {
	oldP, okOld := e.ObjectOld.(*corev1.Pod)
	newP, okNew := e.ObjectNew.(*corev1.Pod)
	if !okOld || !okNew {
		return false
	}
	return (oldP.Labels[labelPlacementRole] == placementRoleLeader && podReady(oldP)) !=
		(newP.Labels[labelPlacementRole] == placementRoleLeader && podReady(newP))
}

// schedulerStateChanged reports whether a Deployment update changes what SchedulerAvailable
// says: the replicas that are Ready, or the replicas wanted (the message counts them).
func schedulerStateChanged(e event.UpdateEvent) bool {
	oldD, okOld := e.ObjectOld.(*appsv1.Deployment)
	newD, okNew := e.ObjectNew.(*appsv1.Deployment)
	if !okOld || !okNew {
		return false
	}
	return oldD.Status.ReadyReplicas != newD.Status.ReadyReplicas ||
		!ptr.Equal(oldD.Spec.Replicas, newD.Spec.Replicas)
}
