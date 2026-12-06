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
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/event"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// The door's pod mounts its NATS credential, so the Deployment is made only once the bus
// reconciler has minted it: a pod made earlier cannot start and leaves a FailedMount warning.
func TestTheDoorWaitsForItsNATSCredentialBeforeItsDeploymentExists(t *testing.T) {
	t.Setenv("OPERATOR_NAMESPACE", defaultOperatorNamespace)
	moot := storeMoot()
	s := storeScheme(t)
	c := fake.NewClientBuilder().WithScheme(s).WithObjects(moot).WithStatusSubresource(&kubemootv1alpha1.Moot{}).Build()
	r := &MootReconciler{Client: c, Scheme: s, ConfigCache: NewConfigCache(), Bus: NewBusStates()}

	if err := r.reconcileDoor(context.Background(), moot); err != nil {
		t.Fatal(err)
	}

	cond := meta.FindStatusCondition(moot.Status.Conditions, kubemootv1alpha1.MootConditionReady)
	if cond == nil || cond.Status != metav1.ConditionFalse || cond.Reason != reasonDoorWaitingOnBus {
		t.Errorf("Ready = %+v, want False with reason %s", cond, reasonDoorWaitingOnBus)
	}
	deps := &appsv1.DeploymentList{}
	if err := c.List(context.Background(), deps); err != nil || len(deps.Items) != 0 {
		t.Errorf("a door was made with no credential: %v %v", err, deps.Items)
	}
	err := c.Get(context.Background(), types.NamespacedName{Namespace: storeTestNS, Name: MootDoorSecretName()}, &corev1.Secret{})
	if !apierrors.IsNotFound(err) {
		t.Errorf("the door's credential is the bus reconciler's to mint: %v", err)
	}
}

func doorRig(t *testing.T, objs ...client.Object) (*MootReconciler, client.Client, *kubemootv1alpha1.Moot) {
	t.Helper()
	t.Setenv("OPERATOR_NAMESPACE", defaultOperatorNamespace)
	moot := storeMoot()
	s := storeScheme(t)
	c := fake.NewClientBuilder().WithScheme(s).WithObjects(append(objs, moot)...).
		WithStatusSubresource(&kubemootv1alpha1.Moot{}).Build()
	return &MootReconciler{Client: c, Scheme: s, ConfigCache: NewConfigCache(), Bus: NewBusStates()}, c, moot
}

func doorSecret() *corev1.Secret {
	return &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: MootDoorSecretName(), Namespace: storeTestNS}}
}

func doorDeployments(t *testing.T, c client.Client) int {
	t.Helper()
	deps := &appsv1.DeploymentList{}
	if err := c.List(context.Background(), deps); err != nil {
		t.Fatal(err)
	}
	return len(deps.Items)
}

func readyReason(moot *kubemootv1alpha1.Moot) string {
	if c := meta.FindStatusCondition(moot.Status.Conditions, kubemootv1alpha1.MootConditionReady); c != nil {
		return c.Reason
	}
	return ""
}

func TestTheDoorIsMadeWhenItsCredentialExists(t *testing.T) {
	r, c, moot := doorRig(t, doorSecret())
	if err := r.reconcileDoor(context.Background(), moot); err != nil {
		t.Fatal(err)
	}
	if n := doorDeployments(t, c); n != 1 {
		t.Errorf("deployments = %d, want the door's", n)
	}
	if readyReason(moot) == reasonDoorWaitingOnBus {
		t.Error("the door waits though its credential exists")
	}
}

func TestTheDoorProceedsWhenItsCredentialIsCreatedLater(t *testing.T) {
	r, c, moot := doorRig(t)
	if err := r.reconcileDoor(context.Background(), moot); err != nil {
		t.Fatal(err)
	}
	if readyReason(moot) != reasonDoorWaitingOnBus || doorDeployments(t, c) != 0 {
		t.Fatalf("the door must wait first: %s", readyReason(moot))
	}
	if err := c.Create(context.Background(), doorSecret()); err != nil {
		t.Fatal(err)
	}
	if err := r.reconcileDoor(context.Background(), moot); err != nil {
		t.Fatal(err)
	}
	if n := doorDeployments(t, c); n != 1 {
		t.Errorf("deployments = %d after the credential appeared", n)
	}
}

func TestTheDoorReturnsToWaitingWhenItsCredentialIsDeleted(t *testing.T) {
	secret := doorSecret()
	r, c, moot := doorRig(t, secret)
	if err := r.reconcileDoor(context.Background(), moot); err != nil {
		t.Fatal(err)
	}
	if err := c.Delete(context.Background(), secret); err != nil {
		t.Fatal(err)
	}
	if err := r.reconcileDoor(context.Background(), moot); err != nil {
		t.Fatal(err)
	}
	if readyReason(moot) != reasonDoorWaitingOnBus {
		t.Errorf("Ready reason = %q, want %s", readyReason(moot), reasonDoorWaitingOnBus)
	}
}

// The Moot reconciles when the door credential appears or goes, and for no other Secret or change.
func TestOnlyTheDoorCredentialsCreationAndDeletionWakeTheMoot(t *testing.T) {
	p := doorCredentialAppearsOrGoes()
	other := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "something-else", Namespace: storeTestNS}}
	if !p.Create(event.CreateEvent{Object: doorSecret()}) || !p.Delete(event.DeleteEvent{Object: doorSecret()}) {
		t.Error("the door credential's creation and deletion must wake the Moot")
	}
	if p.Create(event.CreateEvent{Object: other}) || p.Delete(event.DeleteEvent{Object: other}) ||
		p.Update(event.UpdateEvent{ObjectOld: doorSecret(), ObjectNew: doorSecret()}) {
		t.Error("another Secret, or an update, must not wake the Moot")
	}
}
