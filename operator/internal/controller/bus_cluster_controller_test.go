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

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"

	"github.com/kubemoot/kubemoot/operator/internal/busacct"
	"github.com/kubemoot/kubemoot/operator/pkg/mesh"
	"github.com/kubemoot/kubemoot/operator/pkg/natsaccounts"
)

func (b *busRig) clusterReconcile(t *testing.T) ctrl.Result {
	t.Helper()
	r := &ClusterBusReconciler{Client: b.kc, Bus: b.r, Namespace: busOpNS}
	res, err := r.Reconcile(context.Background(), ctrl.Request{})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// hasClusterAccount reports whether the KUBEMOOT account's key Secret exists.
func (b *busRig) hasClusterAccount(t *testing.T) bool {
	t.Helper()
	var list corev1.SecretList
	err := b.kc.List(context.Background(), &list, client.InNamespace(busOpNS),
		client.MatchingLabels{busacct.LabelAccount: natsaccounts.KubemootAccountName})
	if err != nil {
		t.Fatal(err)
	}
	return len(list.Items) == 1
}

// requireClusterCredentials fails unless the KUBEMOOT account's key Secret and every cluster
// component's credential exist; when says when, for the message.
func (b *busRig) requireClusterCredentials(t *testing.T, when string) {
	t.Helper()
	if !b.hasClusterAccount(t) {
		t.Errorf("the KUBEMOOT account Secret is missing %s", when)
	}
	for _, name := range clusterSecrets() {
		if !b.hasSecret(t, name) {
			t.Errorf("secret %s is missing %s", name, when)
		}
	}
}

func (b *busRig) hasSecret(t *testing.T, name string) bool {
	t.Helper()
	err := b.kc.Get(context.Background(), types.NamespacedName{Namespace: busOpNS, Name: name}, &corev1.Secret{})
	if err != nil && !apierrors.IsNotFound(err) {
		t.Fatal(err)
	}
	return err == nil
}

// clusterSecrets is the Secret of each cluster component; the account's own Secret is checked by label.
func clusterSecrets() []string {
	names := make([]string, 0, len(mesh.ClusterComponents))
	for _, c := range mesh.ClusterComponents {
		names = append(names, ClusterSecretName(c))
	}
	return names
}

// A fresh install has the trust Secret and no crew or Moot: the cluster account and every cluster
// component's credential still appear, so the dashboard and the placement service can start.
func TestTheClusterAccountAndCredentialsExistWithNoCrew(t *testing.T) {
	b := newBusRig(t)
	res := b.clusterReconcile(t)
	if res.RequeueAfter != busResync {
		t.Errorf("the credentials are renewed every %s, got %+v", busResync, res)
	}
	b.requireClusterCredentials(t, "on a cluster with no crew")
	// Running it again on a cluster that has the account changes nothing.
	b.clusterReconcile(t)
}

// Without the trust Secret nothing is made and the reconcile asks again.
func TestTheClusterAccountWaitsForTheTrustSecret(t *testing.T) {
	b := newBusRig(t)
	ctx := context.Background()
	trust := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: busacct.TrustSecret, Namespace: busOpNS}}
	if err := b.kc.Get(ctx, client.ObjectKeyFromObject(trust), trust); err != nil {
		t.Fatal(err)
	}
	if err := b.kc.Delete(ctx, trust); err != nil {
		t.Fatal(err)
	}
	if res := b.clusterReconcile(t); res.RequeueAfter == 0 {
		t.Error("with no trust the reconcile requeues as a safety net")
	}
	// The account's key Secret is only a seed, made before the trust is read; nothing is signed or
	// pushed, and no component gets a credential.
	for _, name := range clusterSecrets() {
		if b.hasSecret(t, name) {
			t.Errorf("secret %s was made without the trust Secret", name)
		}
	}
	// The trust Secret appearing is the event that triggers the reconcile.
	restored := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: busacct.TrustSecret, Namespace: busOpNS}, Data: trust.Data}
	if err := b.kc.Create(ctx, restored); err != nil {
		t.Fatal(err)
	}
	if !trustSecretOnly(busOpNS).Create(event.CreateEvent{Object: restored}) {
		t.Error("the trust Secret appearing does not trigger the cluster reconcile")
	}
	b.clusterReconcile(t)
	b.requireClusterCredentials(t, "after the trust Secret appeared")
}

// Only the trust Secret in the operator's namespace triggers the reconcile.
func TestOnlyTheTrustSecretTriggersTheClusterAccount(t *testing.T) {
	p := trustSecretOnly(busOpNS)
	secret := func(ns, name string) client.Object {
		return &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name}}
	}
	cases := []struct {
		obj  client.Object
		want bool
	}{
		{secret(busOpNS, busacct.TrustSecret), true},
		{secret(busOpNS, ClusterSecretName(mesh.ClusterObserver)), false},
		{secret(busTeam, busacct.TrustSecret), false},
	}
	for _, c := range cases {
		if got := p.Create(event.CreateEvent{Object: c.obj}); got != c.want {
			t.Errorf("%s/%s: triggers %v, want %v", c.obj.GetNamespace(), c.obj.GetName(), got, c.want)
		}
	}
}

// Deleting the only crew drops its namespace's account and leaves the cluster account and its credentials.
func TestDeletingTheOnlyCrewLeavesTheClusterAccount(t *testing.T) {
	b := newBusRig(t, teamNamespace(), teamCrew(busAlpha))
	b.reconcile(t)
	crew := teamCrew(busAlpha)
	if err := b.kc.Delete(context.Background(), crew); err != nil {
		t.Fatal(err)
	}
	b.reconcile(t)
	if names, _ := b.mgr.Namespaces(context.Background()); len(names) != 0 {
		t.Fatalf("the namespace keeps its account: %v", names)
	}
	b.requireClusterCredentials(t, "after the last crew was deleted")
}
