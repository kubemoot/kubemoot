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
	"reflect"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const mootTestNamespace = "team"

func mootFakeClient(t *testing.T, objs ...client.Object) client.Client {
	t.Helper()
	s := runtime.NewScheme()
	if err := kubemootv1alpha1.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	return fake.NewClientBuilder().WithScheme(s).WithObjects(objs...).
		WithStatusSubresource(&kubemootv1alpha1.Moot{}).Build()
}

func mootCrew(name string) *kubemootv1alpha1.Crew {
	return &kubemootv1alpha1.Crew{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: mootTestNamespace}}
}

func TestMootForCrewNamesTheNamespacesMoot(t *testing.T) {
	got := mootForCrew(context.Background(), mootCrew("any"))
	want := types.NamespacedName{Namespace: mootTestNamespace, Name: kubemootv1alpha1.MootName}
	if len(got) != 1 || got[0].NamespacedName != want {
		t.Fatalf("got %v, want one request for %v", got, want)
	}
}

func reconcileFakeMoot(t *testing.T, objs ...client.Object) *kubemootv1alpha1.Moot {
	t.Helper()
	c := mootFakeClient(t, objs...)
	r := &MootReconciler{Client: c}
	key := types.NamespacedName{Namespace: mootTestNamespace, Name: kubemootv1alpha1.MootName}
	if _, err := r.Reconcile(context.Background(), reconcile.Request{NamespacedName: key}); err != nil {
		t.Fatal(err)
	}
	got := &kubemootv1alpha1.Moot{}
	if err := c.Get(context.Background(), key, got); err != nil {
		t.Fatal(err)
	}
	return got
}

func fakeMoot() *kubemootv1alpha1.Moot {
	return &kubemootv1alpha1.Moot{ObjectMeta: metav1.ObjectMeta{
		Name: kubemootv1alpha1.MootName, Namespace: mootTestNamespace, Generation: 3}}
}

func TestMootReconcileAddsFinalizerAndRecordsGeneration(t *testing.T) {
	got := reconcileFakeMoot(t, fakeMoot())
	if len(got.Finalizers) != 1 || got.Finalizers[0] != mootFinalizer {
		t.Errorf("finalizers = %v", got.Finalizers)
	}
	if got.Status.ObservedGeneration != 3 {
		t.Errorf("observedGeneration = %d, want 3", got.Status.ObservedGeneration)
	}
}

func TestMootReconcileListsThisNamespacesLiveCrewsSorted(t *testing.T) {
	elsewhere := mootCrew("zeta")
	elsewhere.Namespace = "other-team"
	leaving := mootCrew("leaving")
	leaving.Finalizers = []string{"x"}
	leaving.DeletionTimestamp = &metav1.Time{Time: metav1.Now().Time}

	got := reconcileFakeMoot(t, fakeMoot(), mootCrew("member-two"), mootCrew("member-one"), elsewhere, leaving)

	want := []kubemootv1alpha1.MootCrewStatus{
		{Name: "member-one", Lifetime: kubemootv1alpha1.MootCrewLifetimeStanding},
		{Name: "member-two", Lifetime: kubemootv1alpha1.MootCrewLifetimeStanding},
	}
	if !reflect.DeepEqual(got.Status.Crews, want) {
		t.Errorf("crews = %v, want %v", got.Status.Crews, want)
	}
}

func TestMootReconcileReportsEverySectionNotYetWired(t *testing.T) {
	got := reconcileFakeMoot(t, fakeMoot())
	if len(got.Status.Conditions) != len(mootConditionTypes) {
		t.Errorf("got %d conditions, want %d", len(got.Status.Conditions), len(mootConditionTypes))
	}
	for _, typ := range mootConditionTypes {
		cond := meta.FindStatusCondition(got.Status.Conditions, typ)
		if cond == nil || cond.Status != metav1.ConditionUnknown || cond.Reason != kubemootv1alpha1.MootReasonNotYetWired {
			t.Errorf("condition %s = %+v, want Unknown NotYetWired", typ, cond)
		}
	}
}

func TestMootReconcileWithoutMootIsNotAnError(t *testing.T) {
	c := mootFakeClient(t, mootCrew("a"))
	r := &MootReconciler{Client: c}
	_, err := r.Reconcile(context.Background(), reconcile.Request{NamespacedName: types.NamespacedName{
		Namespace: mootTestNamespace, Name: kubemootv1alpha1.MootName}})
	if err != nil {
		t.Fatal(err)
	}
}

func TestMootStoreRetainsOnDeleteUnlessSetFalse(t *testing.T) {
	no, yes := false, true
	cases := []struct {
		name string
		s    *kubemootv1alpha1.MootStore
		want bool
	}{
		{"nil store", nil, true},
		{"no value", &kubemootv1alpha1.MootStore{}, true},
		{"explicit yes", &kubemootv1alpha1.MootStore{RetainOnDelete: &yes}, true},
		{"explicit no", &kubemootv1alpha1.MootStore{RetainOnDelete: &no}, false},
	}
	for _, tc := range cases {
		if got := tc.s.RetainsOnDelete(); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestMootReconcileHoldsADeletedMootWhileItHasCrews(t *testing.T) {
	moot := fakeMoot()
	moot.Finalizers = []string{mootFinalizer}
	crew := mootCrew("member-one")
	c := mootFakeClient(t, moot, crew)
	if err := c.Delete(context.Background(), moot); err != nil {
		t.Fatal(err)
	}
	r := &MootReconciler{Client: c}
	key := client.ObjectKeyFromObject(moot)
	if _, err := r.Reconcile(context.Background(), reconcile.Request{NamespacedName: key}); err != nil {
		t.Fatal(err)
	}
	held := &kubemootv1alpha1.Moot{}
	if err := c.Get(context.Background(), key, held); err != nil {
		t.Fatalf("the Moot should be held while its crew remains, got %v", err)
	}
	if cond := meta.FindStatusCondition(held.Status.Conditions, kubemootv1alpha1.MootConditionReady); cond == nil || cond.Reason != reasonDeletionHeld {
		t.Errorf("Ready = %+v, want reason %s", cond, reasonDeletionHeld)
	}
	if err := c.Delete(context.Background(), crew); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Reconcile(context.Background(), reconcile.Request{NamespacedName: key}); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(context.Background(), key, &kubemootv1alpha1.Moot{}); !apierrors.IsNotFound(err) {
		t.Fatalf("the Moot should go once its crew has, got %v", err)
	}
}

func TestMootReconcileLeavesADeletedMootWithoutOurFinalizer(t *testing.T) {
	moot := fakeMoot()
	moot.Finalizers = []string{"other.example/finalizer"}
	c := mootFakeClient(t, moot)
	if err := c.Delete(context.Background(), moot); err != nil {
		t.Fatal(err)
	}
	r := &MootReconciler{Client: c}
	key := client.ObjectKeyFromObject(moot)
	if _, err := r.Reconcile(context.Background(), reconcile.Request{NamespacedName: key}); err != nil {
		t.Fatal(err)
	}
	got := &kubemootv1alpha1.Moot{}
	if err := c.Get(context.Background(), key, got); err != nil || len(got.Finalizers) != 1 {
		t.Fatalf("another controller's finalizer must stay: %v %v", got.Finalizers, err)
	}
}

func TestCrewListChangedPassesOnlyChangesToTheList(t *testing.T) {
	live, leaving := mootCrew("member-one"), mootCrew("member-one")
	leaving.DeletionTimestamp = &metav1.Time{Time: metav1.Now().Time}
	statusOnly := live.DeepCopy()
	statusOnly.Status.Ready = true
	if !crewListChanged.Create(event.CreateEvent{Object: live}) || !crewListChanged.Delete(event.DeleteEvent{Object: live}) {
		t.Error("a Crew created or deleted changes the list")
	}
	if !crewListChanged.Update(event.UpdateEvent{ObjectOld: live, ObjectNew: leaving}) {
		t.Error("a Crew that starts to delete changes the list")
	}
	if crewListChanged.Update(event.UpdateEvent{ObjectOld: live, ObjectNew: statusOnly}) {
		t.Error("a Crew status update leaves the list as it was")
	}
	if crewListChanged.Generic(event.GenericEvent{Object: live}) {
		t.Error("generic events are ignored")
	}
}
