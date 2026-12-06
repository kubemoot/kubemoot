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
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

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
