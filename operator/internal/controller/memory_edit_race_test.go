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
	"net/http"
	"sync"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	authorizationv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/mootstore"
)

const raceWait = 10 * time.Second

// raceStore is the Moot store for one crew's scope, in the order a race needs: its Write returns only after
// the crew's first erasure, and the second erasure waits for the write to land.
type raceStore struct {
	*fakeEditor
	mu          sync.Mutex
	facts       map[string]string
	erases      int
	checked     chan struct{}
	firstErased chan struct{}
	wrote       chan struct{}
}

func newRaceStore() *raceStore {
	return &raceStore{fakeEditor: &fakeEditor{}, facts: map[string]string{}, checked: make(chan struct{}),
		firstErased: make(chan struct{}), wrote: make(chan struct{})}
}

func (s *raceStore) Write(_ context.Context, _, _, id, text string, _ map[string]string, _ string) (mootstore.WriteResult, error) {
	close(s.checked)
	<-s.firstErased
	s.mu.Lock()
	s.facts[id] = text
	s.mu.Unlock()
	close(s.wrote)
	return mootstore.WriteResult{Status: receiptAccepted}, nil
}

func (s *raceStore) Namespace() string                            { return "ns" }
func (s *raceStore) Promote(context.Context, string) (int, error) { return 0, nil }
func (s *raceStore) EraseCrew(_ context.Context, _ string) error {
	s.mu.Lock()
	s.erases++
	n := s.erases
	s.facts = map[string]string{}
	s.mu.Unlock()
	if n == 1 {
		close(s.firstErased)
		return nil
	}
	select {
	case <-s.wrote:
	case <-time.After(raceWait):
	}
	s.mu.Lock()
	s.facts = map[string]string{}
	s.mu.Unlock()
	return nil
}

func raceScheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	s := editScheme()
	if err := corev1.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	if err := appsv1.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	return s
}

// A write that passed its Crew check before the Crew's deletion began, and landed after the retirement erased
// the scope, is cleaned up: the finalizer erases the scope as its last step.
func TestAMemoryWriteRacingACrewDeleteLeavesNothingBehind(t *testing.T) {
	store := newRaceStore()
	crew := existingPilotCrew()
	crew.Finalizers = []string{crewFinalizer}
	moot := mootIn("ns")
	c := fake.NewClientBuilder().WithScheme(raceScheme(t)).
		WithObjects(moot, crew, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "ns"}}, availableStore("ns")).Build()
	srv := &ReportServer{Auth: recordingAuth{asked: &[]authorizationv1.ResourceAttributes{}}, Client: c, Edit: fixedStore[MemoryEditor](store)}
	r := &CrewReconciler{Client: c, Scheme: c.Scheme(), ConfigCache: NewConfigCache(), MemoryStore: fixedStore[CrewRetirement](store)}

	written := make(chan int, 1)
	go func() { written <- edit(srv, http.MethodPut, factPath, bodyX, goodToken).Code }()
	select {
	case <-store.checked: // the write passed the Crew check and is at the store
	case <-time.After(raceWait):
		t.Fatal("the write never reached the store")
	}
	if err := c.Delete(context.Background(), crew); err != nil {
		t.Fatal(err)
	}
	key := client.ObjectKeyFromObject(crew)
	if _, err := r.Reconcile(context.Background(), reconcile.Request{NamespacedName: key}); err != nil {
		t.Fatal(err)
	}
	if code := <-written; code != http.StatusOK {
		t.Fatalf("the racing write was accepted by the store: %d", code)
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	if len(store.facts) != 0 || store.erases != 2 {
		t.Fatalf("the late write left %v after %d erasures; the last step must erase again", store.facts, store.erases)
	}
	if err := c.Get(context.Background(), key, &kubemootv1alpha1.Crew{}); err == nil {
		t.Error("the Crew should be gone once its scope is erased")
	}
}

// A Crew being deleted takes no new write, and a Crew the cache has not seen yet is found by the API reader.
func TestAMemoryWriteChecksTheCrewThroughTheAPIReaderAndRefusesAGoingCrew(t *testing.T) {
	f := &fakeEditor{}
	s, _ := editServer(f)
	s.Client = fake.NewClientBuilder().WithScheme(editScheme()).WithObjects(mootIn("ns")).Build() // a cache that lacks the Crew
	if rec := edit(s, http.MethodPut, factPath, bodyX, goodToken); rec.Code != http.StatusNotFound {
		t.Fatalf("the stale cache refuses: %d", rec.Code)
	}
	s.CrewReader = fake.NewClientBuilder().WithScheme(editScheme()).WithObjects(existingPilotCrew()).Build()
	if rec := edit(s, http.MethodPut, factPath, bodyX, goodToken); rec.Code != http.StatusOK {
		t.Errorf("the API reader sees the Crew a moment after it was made: %d %s", rec.Code, rec.Body)
	}
	going := existingPilotCrew()
	now := metav1.Now()
	going.DeletionTimestamp, going.Finalizers = &now, []string{crewFinalizer}
	s.CrewReader = fake.NewClientBuilder().WithScheme(editScheme()).WithObjects(going).Build()
	if rec := edit(s, http.MethodPut, factPath, bodyX, goodToken); rec.Code != http.StatusNotFound {
		t.Errorf("a Crew that is being deleted takes no new write: %d", rec.Code)
	}
}

// availableStore is the Moot store's Deployment of a namespace with one available replica: a live store.
func availableStore(namespace string) *appsv1.Deployment {
	return &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: MootStoreName, Namespace: namespace},
		Status: appsv1.DeploymentStatus{Replicas: 1, AvailableReplicas: 1}}
}
