package controller

import (
	"context"
	"errors"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

type fakeRetirement struct {
	namespace  string
	promoteErr error
	eraseErr   error
	calls      []string
}

func (f *fakeRetirement) Namespace() string { return f.namespace }

func (f *fakeRetirement) Promote(_ context.Context, crew string) (int, error) {
	f.calls = append(f.calls, "promote "+crew)
	return 2, f.promoteErr
}

func (f *fakeRetirement) EraseCrew(_ context.Context, crew string) error {
	f.calls = append(f.calls, "erase "+crew)
	return f.eraseErr
}

func retiringCrew() *kubemootv1alpha1.Crew {
	return &kubemootv1alpha1.Crew{ObjectMeta: metav1.ObjectMeta{Name: busScout, Namespace: testNamespaceA}}
}

func TestARetiringCrewsFactsMoveToTheMootBeforeItsScopeIsForgotten(t *testing.T) {
	f := &fakeRetirement{namespace: testNamespaceA}
	r := &CrewReconciler{MemoryStore: fixedStore[CrewRetirement](f)}
	if err := r.retireCrewMemory(context.Background(), retiringCrew()); err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 2 || f.calls[0] != "promote "+busScout || f.calls[1] != "erase "+busScout {
		t.Fatalf("calls %v: promotion comes first, so forgetting never loses a fact", f.calls)
	}
}

func TestNothingMovesWithoutAStore(t *testing.T) {
	if err := (&CrewReconciler{}).retireCrewMemory(context.Background(), retiringCrew()); err != nil {
		t.Fatal(err)
	}
}

func TestACrewIsRetiredThroughTheStoreOfItsOwnNamespace(t *testing.T) {
	var asked []string
	r := &CrewReconciler{MemoryStore: func(namespace string) CrewRetirement {
		asked = append(asked, namespace)
		return &fakeRetirement{namespace: namespace}
	}}
	if err := r.retireCrewMemory(context.Background(), retiringCrew()); err != nil {
		t.Fatal(err)
	}
	if len(asked) != 1 || asked[0] != retiringCrew().Namespace {
		t.Fatalf("the crew was retired through the stores of %v", asked)
	}
}

func TestAFailedPromotionKeepsTheCrewAndNeverForgetsItsFacts(t *testing.T) {
	boom := errors.New("store unavailable")
	f := &fakeRetirement{namespace: testNamespaceA, promoteErr: boom}
	err := (&CrewReconciler{MemoryStore: fixedStore[CrewRetirement](f)}).retireCrewMemory(context.Background(), retiringCrew())
	if !errors.Is(err, boom) {
		t.Fatalf("the failure is returned so the finalizer holds: %v", err)
	}
	if len(f.calls) != 1 {
		t.Fatalf("a failed promotion must not be followed by forgetting: %v", f.calls)
	}
	f = &fakeRetirement{namespace: testNamespaceA, eraseErr: boom}
	if err := (&CrewReconciler{MemoryStore: fixedStore[CrewRetirement](f)}).retireCrewMemory(context.Background(), retiringCrew()); !errors.Is(err, boom) {
		t.Fatalf("a failed erase is retried too: %v", err)
	}
}
