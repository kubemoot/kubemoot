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

func retiringCrew(namespace string) *kubemootv1alpha1.Crew {
	return &kubemootv1alpha1.Crew{ObjectMeta: metav1.ObjectMeta{Name: "scout", Namespace: namespace}}
}

func TestARetiringCrewsFactsMoveToTheMootBeforeItsScopeIsForgotten(t *testing.T) {
	f := &fakeRetirement{namespace: "team-a"}
	r := &CrewReconciler{MemoryStore: f}
	if err := r.retireCrewMemory(context.Background(), retiringCrew("team-a")); err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 2 || f.calls[0] != "promote scout" || f.calls[1] != "erase scout" {
		t.Fatalf("calls %v: promotion comes first, so forgetting never loses a fact", f.calls)
	}
}

func TestNothingMovesWithoutAStoreOrForACrewOfAnotherNamespace(t *testing.T) {
	if err := (&CrewReconciler{}).retireCrewMemory(context.Background(), retiringCrew("team-a")); err != nil {
		t.Fatal(err)
	}
	f := &fakeRetirement{namespace: "team-b"}
	if err := (&CrewReconciler{MemoryStore: f}).retireCrewMemory(context.Background(), retiringCrew("team-a")); err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 0 {
		t.Fatalf("a crew of another Moot is not this store's: %v", f.calls)
	}
}

func TestAFailedPromotionKeepsTheCrewAndNeverForgetsItsFacts(t *testing.T) {
	boom := errors.New("store unavailable")
	f := &fakeRetirement{namespace: "team-a", promoteErr: boom}
	err := (&CrewReconciler{MemoryStore: f}).retireCrewMemory(context.Background(), retiringCrew("team-a"))
	if !errors.Is(err, boom) {
		t.Fatalf("the failure is returned so the finalizer holds: %v", err)
	}
	if len(f.calls) != 1 {
		t.Fatalf("a failed promotion must not be followed by forgetting: %v", f.calls)
	}
	f = &fakeRetirement{namespace: "team-a", eraseErr: boom}
	if err := (&CrewReconciler{MemoryStore: f}).retireCrewMemory(context.Background(), retiringCrew("team-a")); !errors.Is(err, boom) {
		t.Fatalf("a failed erase is retried too: %v", err)
	}
}
