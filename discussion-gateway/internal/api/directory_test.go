package api

import (
	"context"
	"errors"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic/fake"
)

const (
	groupStaffName = "staff-group"
	keyMetadata    = "metadata"
)

func crewObject(name string, spec, status map[string]interface{}) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "kubemoot.ai/v1alpha1", "kind": "Crew",
		keyMetadata: map[string]interface{}{"name": name, "namespace": "ns"},
		"spec":      spec, "status": status,
	}}
}

func TestTheDirectoryReadsTheFieldsTheDoorUses(t *testing.T) {
	scheme := runtime.NewScheme()
	dyn := fake.NewSimpleDynamicClientWithCustomListKinds(scheme, map[schema.GroupVersionResource]string{crewsGVR: "CrewList"},
		crewObject("a", map[string]interface{}{"description": "about A"}, map[string]interface{}{"ready": true, "phase": "Running"}),
		crewObject("b", map[string]interface{}{"discussion": map[string]interface{}{
			"enabled": false, "restrictTo": map[string]interface{}{"issuerGroups": []interface{}{groupStaffName}},
		}}, nil),
	)
	dir := NewKubeCrews(dyn, "ns")
	a, err := dir.Get(context.Background(), "a")
	if err != nil || !a.Enabled || !a.Ready || a.Description != "about A" || !a.Restrict.Empty() {
		t.Fatalf("a: %+v %v", a, err)
	}
	b, err := dir.Get(context.Background(), "b")
	if err != nil || b.Enabled || b.Restrict.Empty() || b.Restrict.IssuerGroups[0] != groupStaffName {
		t.Fatalf("b: %+v %v", b, err)
	}
	assertNotFound(t, dir)
}

func assertNotFound(t *testing.T, dir *KubeCrews) {
	t.Helper()
	if _, err := dir.Get(context.Background(), "missing"); !errors.Is(err, ErrCrewNotFound) {
		t.Fatalf("a crew that is not there: %v", err)
	}
}

func TestTheDirectoryListsCrewsByName(t *testing.T) {
	dyn := fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{crewsGVR: "CrewList"},
		crewObject("b", map[string]interface{}{}, nil), crewObject("a", map[string]interface{}{}, nil))
	list, err := NewKubeCrews(dyn, "ns").List(context.Background())
	if err != nil || len(list) != 2 || list[0].Name != "a" {
		t.Fatalf("list: %+v %v", list, err)
	}
}

// A restriction the door cannot read is an error, never a crew served without it.
func TestARestrictionTheDoorCannotReadIsAnErrorNotAnOpenCrew(t *testing.T) {
	for name, restrict := range map[string]interface{}{
		"names nothing": map[string]interface{}{},
		"not-an-object": groupStaffName,
		"wrong type":    map[string]interface{}{"issuerGroups": groupStaffName},
	} {
		obj := crewObject("c", map[string]interface{}{"discussion": map[string]interface{}{"restrictTo": restrict}}, nil)
		if c, err := crewOf(obj); err == nil {
			t.Errorf("%s: served as %+v", name, c)
		}
	}
}

// The directory says when a crew changes: once when the watch begins, and again for each change.
func TestTheDirectorySaysWhenACrewChanges(t *testing.T) {
	dyn := fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{crewsGVR: "CrewList"})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	changes, err := NewKubeCrews(dyn, "ns").Changes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	waitChange(t, changes)
	if _, err := dyn.Resource(crewsGVR).Namespace("ns").Create(ctx, crewObject("a", map[string]interface{}{}, nil), metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	waitChange(t, changes)
}

func waitChange(t *testing.T, changes <-chan struct{}) {
	t.Helper()
	select {
	case _, ok := <-changes:
		if !ok {
			t.Fatal("the watch ended")
		}
	case <-time.After(10 * time.Second): // a safety net for a failing test
		t.Fatal("no change was reported")
	}
}
