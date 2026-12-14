package controller

import (
	"context"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

func ownerKinds(c *kubemootv1alpha1.Crew) []string {
	out := make([]string, 0, len(c.OwnerReferences))
	for _, o := range c.OwnerReferences {
		out = append(out, o.Kind+"/"+o.Name)
	}
	return out
}

func ownerScene(t *testing.T, objs ...client.Object) (*CrewReconciler, *kubemootv1alpha1.Moot) {
	t.Helper()
	cl := fake.NewClientBuilder().WithScheme(raceScheme(t)).WithObjects(objs...).Build()
	moot := &kubemootv1alpha1.Moot{ObjectMeta: metav1.ObjectMeta{Name: lifecycleNS, UID: "moot-uid"}}
	return &CrewReconciler{Client: cl, Scheme: cl.Scheme()}, moot
}

func reconcileOwnersOf(t *testing.T, r *CrewReconciler, moot *kubemootv1alpha1.Moot, name string) *kubemootv1alpha1.Crew {
	t.Helper()
	c := &kubemootv1alpha1.Crew{}
	if err := r.Get(context.Background(), types.NamespacedName{Namespace: lifecycleNS, Name: name}, c); err != nil {
		t.Fatal(err)
	}
	if err := r.reconcileOwners(context.Background(), c, moot); err != nil {
		t.Fatal(err)
	}
	got := &kubemootv1alpha1.Crew{}
	if err := r.Get(context.Background(), client.ObjectKeyFromObject(c), got); err != nil {
		t.Fatal(err)
	}
	return got
}

func TestTheMootOwnsEveryCrewOfItsNamespaceOnce(t *testing.T) {
	standing := &kubemootv1alpha1.Crew{ObjectMeta: metav1.ObjectMeta{Name: "pilot", Namespace: lifecycleNS}}
	r, moot := ownerScene(t, standing)
	got := reconcileOwnersOf(t, r, moot, "pilot")
	if len(got.OwnerReferences) != 1 || got.OwnerReferences[0].Kind != "Moot" || got.OwnerReferences[0].UID != "moot-uid" {
		t.Fatalf("owners %v", ownerKinds(got))
	}
	again := reconcileOwnersOf(t, r, moot, "pilot")
	if again.ResourceVersion != got.ResourceVersion {
		t.Fatal("a crew that is already owned is not written again")
	}
}

func TestAParentCrewOwnsItsSubCrewNextToTheMoot(t *testing.T) {
	parent := &kubemootv1alpha1.Crew{ObjectMeta: metav1.ObjectMeta{Name: "lead", Namespace: lifecycleNS, UID: "lead-uid"}}
	sub := ephemeralCrewAt(lifecycleBase)
	sub.Spec.Lifecycle.Parent = "lead"
	r, moot := ownerScene(t, parent, sub)
	got := reconcileOwnersOf(t, r, moot, lifecycleCrew)
	if len(got.OwnerReferences) != 2 {
		t.Fatalf("the Moot and the parent own the sub-crew: %v", ownerKinds(got))
	}
}

func TestAMissingOrSelfNamedParentLeavesTheCrewWithTheMootAlone(t *testing.T) {
	for _, parent := range []string{"gone", lifecycleCrew} {
		sub := ephemeralCrewAt(lifecycleBase)
		sub.Spec.Lifecycle.Parent = parent
		r, moot := ownerScene(t, sub)
		got := reconcileOwnersOf(t, r, moot, lifecycleCrew)
		if len(got.OwnerReferences) != 1 || got.OwnerReferences[0].Kind != "Moot" {
			t.Fatalf("parent %q: owners %v", parent, ownerKinds(got))
		}
	}
}

func TestACrewWhoseParentIsGoingIsNotGivenItAsOwner(t *testing.T) {
	now := metav1.Now()
	parent := &kubemootv1alpha1.Crew{ObjectMeta: metav1.ObjectMeta{Name: "lead", Namespace: lifecycleNS, UID: "lead-uid",
		DeletionTimestamp: &now, Finalizers: []string{crewFinalizer}}}
	sub := ephemeralCrewAt(lifecycleBase)
	sub.Spec.Lifecycle.Parent = "lead"
	r, moot := ownerScene(t, parent, sub)
	if got := reconcileOwnersOf(t, r, moot, lifecycleCrew); len(got.OwnerReferences) != 1 {
		t.Fatalf("owners %v", ownerKinds(got))
	}
}

func TestTheMootListsEachCrewWithItsLifetime(t *testing.T) {
	standing := &kubemootv1alpha1.Crew{ObjectMeta: metav1.ObjectMeta{Name: "pilot", Namespace: lifecycleNS}}
	cl := fake.NewClientBuilder().WithScheme(raceScheme(t)).WithObjects(standing, ephemeralCrewAt(lifecycleBase)).Build()
	got, err := (&MootReconciler{Client: cl}).listCrews(context.Background(), lifecycleNS)
	if err != nil {
		t.Fatal(err)
	}
	want := []kubemootv1alpha1.MootCrewStatus{{Name: "pilot", Lifetime: kubemootv1alpha1.MootCrewLifetimeStanding},
		{Name: lifecycleCrew, Lifetime: kubemootv1alpha1.MootCrewLifetimeEphemeral}}
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("got %v, want %v", got, want)
	}
}
