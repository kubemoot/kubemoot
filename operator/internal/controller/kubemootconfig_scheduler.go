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

	appsv1 "k8s.io/api/apps/v1"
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
	// reasonPlacementServiceReady is True: a placement service replica reports Ready, which only
	// the elected leader does, so a Ready replica is one that answers /placement/v1.
	reasonPlacementServiceReady = "PlacementServiceReady"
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
// Deployments the operator namespace holds. It reads state only: a replica is Ready when
// its readiness probe passes, and only the leader's does, so no timer and no request to the
// service is needed.
func schedulerCondition(deployments []appsv1.Deployment, now metav1.Time) metav1.Condition {
	c := metav1.Condition{Type: conditionTypeSchedulerAvailable, LastTransitionTime: now}
	if len(deployments) == 0 {
		c.Status, c.Reason = metav1.ConditionFalse, reasonPlacementServiceMissing
		c.Message = "The install has no placement service Deployment, so no model call is placed"
		return c
	}
	var ready, desired int32
	for i := range deployments {
		ready += deployments[i].Status.ReadyReplicas
		if r := deployments[i].Spec.Replicas; r != nil {
			desired += *r
		}
	}
	if ready > 0 {
		c.Status, c.Reason = metav1.ConditionTrue, reasonPlacementServiceReady
		c.Message = "The placement service has a Ready leader and places model calls"
		return c
	}
	c.Status, c.Reason = metav1.ConditionFalse, reasonPlacementServiceNotReady
	c.Message = fmt.Sprintf("The placement service has no Ready replica (0 of %d), so no model call is placed", desired)
	return c
}

// schedulerRetryAfter is how soon the operator reads the Deployments again after a read failed. It is
// a retry of a failed read, the safety net for a missed event, not a clock the state waits on.
const schedulerRetryAfter = 30 * time.Second

// unobservedScheduler is the condition when the Deployments cannot be read.
func unobservedScheduler(err error, now metav1.Time) metav1.Condition {
	return metav1.Condition{Type: conditionTypeSchedulerAvailable, Status: metav1.ConditionUnknown,
		Reason: reasonPlacementServiceUnobserved, LastTransitionTime: now,
		Message: fmt.Sprintf("The placement service could not be observed: %v", err)}
}

// observeScheduler reads the placement service Deployments of the operator's namespace.
func (r *KubemootConfigReconciler) observeScheduler(ctx context.Context, now metav1.Time) metav1.Condition {
	var list appsv1.DeploymentList
	err := r.List(ctx, &list, client.InNamespace(operatorNamespace()),
		client.MatchingLabels{labelComponent: componentPlacementService})
	if err != nil {
		return unobservedScheduler(err, now)
	}
	return schedulerCondition(list.Items, now)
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
