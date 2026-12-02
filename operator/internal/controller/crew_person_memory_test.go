/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package controller

import (
	"errors"
	"sort"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// fakePersonStore is an in-memory crew memory bucket.
type fakePersonStore struct {
	keys      map[string]bool
	listErr   error
	deleteErr map[string]error
	lists     int
}

func newFakePersonStore(keys ...string) *fakePersonStore {
	s := &fakePersonStore{keys: map[string]bool{}, deleteErr: map[string]error{}}
	for _, k := range keys {
		s.keys[k] = true
	}
	return s
}

func (s *fakePersonStore) ListKVKeys(bucket string) ([]string, error) {
	s.lists++
	if s.listErr != nil {
		return nil, s.listErr
	}
	out := make([]string, 0, len(s.keys))
	for k := range s.keys {
		out = append(out, k)
	}
	sort.Strings(out)
	return out, nil
}

func (s *fakePersonStore) CrewMemoryDelete(_, key string) error {
	if err := s.deleteErr[key]; err != nil {
		return err
	}
	delete(s.keys, key)
	return nil
}

func (s *fakePersonStore) left() string {
	out := make([]string, 0, len(s.keys))
	for k := range s.keys {
		out = append(out, k)
	}
	sort.Strings(out)
	return strings.Join(out, ",")
}

const (
	factPersonA  = "ns.person-crew.u.aaa.prefs.style"
	factPersonB  = "ns.person-crew.u.bbb.prefs.style"
	factCrew     = "ns.person-crew.gpu.rig0"
	factCrewU    = "ns.person-crew.u.style"
	factOther    = "ns.other.u.aaa.prefs.style"
	personMemory = "PersonMemory"

	personCrewName = "person-crew"
	window30d      = "30d"
)

func crewForPerson(scope *kubemootv1alpha1.PersonMemoryScope) *kubemootv1alpha1.Crew {
	c := &kubemootv1alpha1.Crew{ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: personCrewName}}
	c.Spec.Memory = &kubemootv1alpha1.CrewMemoryConfig{PersonScope: scope}
	return c
}

func storeWithEveryKind() *fakePersonStore {
	return newFakePersonStore(factPersonA, factPersonB, factCrew, factCrewU, factOther)
}

func TestTurningTheOptInOffDeletesEveryPersonsFactsAndNothingElse(t *testing.T) {
	store := storeWithEveryKind()
	r := &CrewReconciler{personStore: store}
	crew := crewForPerson(nil) // no personScope: off

	if retry := r.reconcilePersonMemory(crew); retry {
		t.Fatal("a delete that worked asked for a retry")
	}
	if got, want := store.left(), strings.Join([]string{factOther, factCrew, factCrewU}, ","); got != want {
		t.Errorf("left %s, want %s", got, want)
	}
	c := meta.FindStatusCondition(crew.Status.Conditions, personMemory)
	if c == nil || c.Status != metav1.ConditionFalse || c.Reason != reasonPersonMemoryOff {
		t.Errorf("condition = %+v", c)
	}
}

func TestAnExplicitlyDisabledScopeDeletesToo(t *testing.T) {
	store := storeWithEveryKind()
	r := &CrewReconciler{personStore: store}
	r.reconcilePersonMemory(crewForPerson(&kubemootv1alpha1.PersonMemoryScope{Enabled: false, Retention: window30d}))
	if strings.Contains(store.left(), factPersonA) || strings.Contains(store.left(), factPersonB) {
		t.Errorf("person facts left: %s", store.left())
	}
}

func TestWhileTheOptInIsOnNothingIsDeleted(t *testing.T) {
	store := storeWithEveryKind()
	r := &CrewReconciler{personStore: store}
	crew := crewForPerson(&kubemootv1alpha1.PersonMemoryScope{Enabled: true, Retention: window30d})
	if retry := r.reconcilePersonMemory(crew); retry {
		t.Error("asked for a retry")
	}
	if len(store.keys) != 5 {
		t.Errorf("left %s", store.left())
	}
	if c := meta.FindStatusCondition(crew.Status.Conditions, personMemory); c == nil || c.Status != metav1.ConditionTrue {
		t.Errorf("condition = %+v", c)
	}
}

func TestAnUnusableRetentionKeepsPersonMemoryOffAndClearsIt(t *testing.T) {
	store := storeWithEveryKind()
	r := &CrewReconciler{personStore: store}
	r.reconcilePersonMemory(crewForPerson(&kubemootv1alpha1.PersonMemoryScope{Enabled: true, Retention: retentionNever}))
	if strings.Contains(store.left(), factPersonA) {
		t.Errorf("person facts left: %s", store.left())
	}
}

func TestAFailedDeleteIsRetriedAndNotReportedAsDone(t *testing.T) {
	store := storeWithEveryKind()
	store.deleteErr[factPersonB] = errors.New("nats timeout")
	r := &CrewReconciler{personStore: store}
	crew := crewForPerson(nil)

	if retry := r.reconcilePersonMemory(crew); !retry {
		t.Fatal("a failed delete did not ask for a retry")
	}
	c := meta.FindStatusCondition(crew.Status.Conditions, personMemory)
	if c == nil || c.Reason != reasonPersonMemoryFailed {
		t.Fatalf("condition = %+v, want ClearFailed", c)
	}
	if !strings.Contains(store.left(), factPersonB) {
		t.Fatal("the key that could not be deleted is gone")
	}
	// The next reconcile, with the store working, finishes the job.
	delete(store.deleteErr, factPersonB)
	if retry := r.reconcilePersonMemory(crew); retry {
		t.Fatal("still retrying after the store recovered")
	}
	if strings.Contains(store.left(), factPersonB) {
		t.Errorf("person facts left: %s", store.left())
	}
	if c := meta.FindStatusCondition(crew.Status.Conditions, personMemory); c.Reason != reasonPersonMemoryOff {
		t.Errorf("condition = %+v, want Disabled", c)
	}
}

func TestAnUnreadableBucketIsRetried(t *testing.T) {
	store := storeWithEveryKind()
	store.listErr = errors.New("not ready")
	r := &CrewReconciler{personStore: store}
	if retry := r.reconcilePersonMemory(crewForPerson(nil)); !retry {
		t.Error("an unreadable bucket was taken for an empty one")
	}
}

func TestOnceClearedTheBucketIsNotReadOnEveryReconcile(t *testing.T) {
	store := storeWithEveryKind()
	r := &CrewReconciler{personStore: store}
	crew := crewForPerson(nil)
	r.reconcilePersonMemory(crew)
	after := store.lists
	r.reconcilePersonMemory(crew)
	if store.lists != after {
		t.Errorf("the bucket was listed again (%d -> %d)", after, store.lists)
	}
}

func TestTurningTheOptInOnThenOffClearsAgain(t *testing.T) {
	store := newFakePersonStore()
	r := &CrewReconciler{personStore: store}
	crew := crewForPerson(nil)
	r.reconcilePersonMemory(crew) // off, cleared
	crew.Spec.Memory.PersonScope = &kubemootv1alpha1.PersonMemoryScope{Enabled: true}
	r.reconcilePersonMemory(crew) // on
	store.keys[factPersonA] = true
	crew.Spec.Memory.PersonScope.Enabled = false
	r.reconcilePersonMemory(crew) // off again
	if strings.Contains(store.left(), factPersonA) {
		t.Errorf("person facts left: %s", store.left())
	}
}

func TestPersonMemoryEnvIsOffUnlessOptedInWithAUsableWindow(t *testing.T) {
	for name, tc := range map[string]struct {
		scope   *kubemootv1alpha1.PersonMemoryScope
		enabled bool
		seconds int64
	}{
		"no opt-in":        {nil, false, 0},
		"disabled":         {&kubemootv1alpha1.PersonMemoryScope{Retention: "7d"}, false, 0},
		"default window":   {&kubemootv1alpha1.PersonMemoryScope{Enabled: true}, true, 30 * 24 * 3600},
		"seven days":       {&kubemootv1alpha1.PersonMemoryScope{Enabled: true, Retention: "7d"}, true, 7 * 24 * 3600},
		"never is refused": {&kubemootv1alpha1.PersonMemoryScope{Enabled: true, Retention: retentionNever}, false, 0},
	} {
		on, secs := personMemoryEnv(crewForPerson(tc.scope))
		if on != tc.enabled || secs != tc.seconds {
			t.Errorf("%s: personMemoryEnv = %v, %d; want %v, %d", name, on, secs, tc.enabled, tc.seconds)
		}
	}
}
