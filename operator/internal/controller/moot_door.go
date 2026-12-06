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
	"os"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const (
	// reasonDoorStarting: the door's Deployment has no ready replica yet.
	reasonDoorStarting = "Starting"
	// reasonDoorWaitingOnBus: the door's NATS credential is not minted yet, so its Deployment is not created.
	reasonDoorWaitingOnBus = "WaitingForBus"
	// reasonDoorReady: the door serves the namespace's crews.
	reasonDoorReady = "Ready"
	// reasonDoorFailed: the door's objects could not be reconciled.
	reasonDoorFailed = "Failed"
)

// reconcileDoor brings up the Moot's one discussion gateway, which serves every crew of the
// namespace, and records the door address and the conditions that describe who may ask and
// whether the tools can act as the asker. A failure to build the door is returned after the
// Ready condition says so; the conditions are informational and a failure to read the namespace
// for them is logged and leaves the last one in place.
func (r *MootReconciler) reconcileDoor(ctx context.Context, moot *kubemootv1alpha1.Moot) error {
	d := mootDoor(moot)
	doors := r.doors()
	if r.Bus != nil && !secretExists(ctx, r.Client, MootDoorSecretName(), moot.Status.Namespace) {
		// The pod mounts its credential: created before the bus reconciler mints it, the pod could not
		// start and the kubelet would report FailedMount until the Secret appears. The bus state
		// changing when the account is ready brings this Moot back here.
		setMootCondition(moot, kubemootv1alpha1.MootConditionReady, metav1.ConditionFalse, reasonDoorWaitingOnBus,
			"The door's NATS credential is not minted yet")
		return nil
	}
	if err := doors.reconcileNetworkPolicies(ctx, d); err != nil {
		setMootCondition(moot, kubemootv1alpha1.MootConditionReady, metav1.ConditionFalse, reasonDoorFailed,
			fmt.Sprintf("Failed to reconcile network policies: %v", err))
		return err
	}
	ready, err := doors.reconcile(ctx, d)
	if err != nil {
		setMootCondition(moot, kubemootv1alpha1.MootConditionReady, metav1.ConditionFalse, reasonDoorFailed, err.Error())
		return err
	}
	moot.Status.DoorAddress = d.address()
	if gw := os.Getenv("GATEWAY_HOSTNAME"); gw != "" {
		moot.Status.DoorAddress = "https://" + gw + "/api/v1/namespaces/" + moot.Status.Namespace
	}
	if !ready {
		setMootCondition(moot, kubemootv1alpha1.MootConditionReady, metav1.ConditionFalse, reasonDoorStarting,
			startingMessage(ctx, r.Client, "door", moot.Status.Namespace, d.labels()))
	} else {
		setMootCondition(moot, kubemootv1alpha1.MootConditionReady, metav1.ConditionTrue, reasonDoorReady,
			"The door serves the namespace's crews.")
	}
	r.reconcileAccessConditions(ctx, moot)
	return nil
}

// doorCredentialAppearsOrGoes passes the creation and deletion of a door credential Secret: the
// state the door waits on (its Deployment is made once the Secret exists, and the Moot is not
// Ready without it). Nothing else about the Secret changes what the Moot does, so updates are dropped.
func doorCredentialAppearsOrGoes() predicate.Funcs {
	isDoorSecret := func(o client.Object) bool { return o.GetName() == MootDoorSecretName() }
	return predicate.Funcs{
		CreateFunc:  func(e event.CreateEvent) bool { return isDoorSecret(e.Object) },
		DeleteFunc:  func(e event.DeleteEvent) bool { return isDoorSecret(e.Object) },
		UpdateFunc:  func(event.UpdateEvent) bool { return false },
		GenericFunc: func(event.GenericEvent) bool { return false },
	}
}

// reconcileAccessConditions records the conditions that describe who may ask and whether the
// namespace's tools can act as the asker. They are informational: a failure to read the
// namespace is logged and leaves the last condition in place, and never fails the reconcile.
func (r *MootReconciler) reconcileAccessConditions(ctx context.Context, moot *kubemootv1alpha1.Moot) {
	reconcileAuthentication(moot, r.AskerPolicyHosts)
	warnNoAccessBlock(ctx, moot)
	if err := reconcileCallerCredentials(ctx, r.Client, moot); err != nil {
		logf.FromContext(ctx).Error(err, "Failed to check the Moot's caller credentials", "namespace", moot.Status.Namespace)
	}
	if err := reconcileConnectedAccounts(ctx, r.Client, moot, r.RegisteredAccounts); err != nil {
		logf.FromContext(ctx).Error(err, "Failed to check the Moot's connected accounts", "namespace", moot.Status.Namespace)
	}
}

// reconcileCallerCredentials records the CallerCredentials condition of a Moot whose namespace
// has a tool server in mode Required: True when a verifier passes the person's token to tools and
// the pieces that carry it exist, False with the reason when one is missing, so a server that can
// never get a token is visible. A Moot in a namespace with no such server carries no condition.
func reconcileCallerCredentials(ctx context.Context, c client.Reader, moot *kubemootv1alpha1.Moot) error {
	required, err := requiredCredentialServers(ctx, c, moot.Status.Namespace)
	if err != nil {
		return err
	}
	if len(required) == 0 {
		meta.RemoveStatusCondition(&moot.Status.Conditions, conditionTypeCallerCredentials)
		return nil
	}
	status, reason, message, err := callerCredentialState(ctx, c, moot, required)
	if err != nil {
		return err
	}
	setMootCondition(moot, conditionTypeCallerCredentials, status, reason, message)
	return nil
}

// doors is the door machinery of a Moot reconciler.
func (r *MootReconciler) doors() doorReconciler {
	return doorReconciler{
		Client: r.Client, Scheme: r.Scheme, ConfigCache: r.ConfigCache, NetPol: r.NetPol,
		GatewayTLS: r.GatewayTLS, Recorder: r.Recorder, AskerPolicyHosts: r.AskerPolicyHosts,
		AccountBrokerURL: r.AccountBrokerURL, MemoryStore: r.MemoryStore,
	}
}

// removeDoorRBAC removes the cluster-scoped RBAC of the Moot's door, which no owner reference
// collects. Everything else the door owns goes with the Moot.
func (r *MootReconciler) removeDoorRBAC(ctx context.Context, moot *kubemootv1alpha1.Moot) {
	r.doors().deleteClusterRBAC(ctx, mootDoor(moot))
}
