package controller

import (
	"context"
	"errors"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/identity"
)

// The report service applies the crew's own narrowing as the door does: a subscriber or a hop's
// person the crew bars is refused, and a crew that declares none changes nothing.
func TestTheReportServiceAppliesACrewsRestriction(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = kubemootv1alpha1.AddToScheme(scheme)
	crewWith := func(name string, r *kubemootv1alpha1.AskerRule) *kubemootv1alpha1.Crew {
		return &kubemootv1alpha1.Crew{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "ns"},
			Spec:       kubemootv1alpha1.CrewSpec{Discussion: &kubemootv1alpha1.DiscussionConfig{RestrictTo: r}},
		}
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(
		crewWith("open", nil),
		crewWith("staff-only", &kubemootv1alpha1.AskerRule{IssuerGroups: []string{"staff"}}),
		crewWith("account-only", &kubemootv1alpha1.AskerRule{ConnectedAccount: celAccount}),
	).Build()
	staff := &identity.Identity{Issuer: identity.HopIssuerPrefix + "d", Subject: "jane", Groups: []string{"staff"}}
	guest := &identity.Identity{Issuer: svcName, Subject: "joe"}
	for name, tc := range map[string]struct {
		crew string
		id   *identity.Identity
		ok   bool
	}{
		"no restriction":                             {"open", guest, true},
		"in the group":                               {"staff-only", staff, true},
		"a subscriber with no groups":                {"staff-only", guest, false},
		"an account the report service cannot check": {"account-only", staff, false},
	} {
		err := crewRestrictionAdmits(context.Background(), c, types.NamespacedName{Namespace: "ns", Name: tc.crew}, tc.id)
		if (err == nil) != tc.ok || (err != nil && !errors.Is(err, errForbidden)) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := crewRestrictionAdmits(context.Background(), c, types.NamespacedName{Namespace: "ns", Name: "vanished"}, staff); err == nil {
		t.Error("a crew that cannot be read admitted")
	}
}

func TestARestrictionNamingAnUndeclaredAccountIsReportedOutsideTheMoot(t *testing.T) {
	crew := &kubemootv1alpha1.Crew{Spec: kubemootv1alpha1.CrewSpec{Discussion: &kubemootv1alpha1.DiscussionConfig{
		RestrictTo: &kubemootv1alpha1.AskerRule{ConnectedAccount: celAccount}}}}
	reconcileRestriction(crew, mootWithAccess("ns", nil))
	if c := findCrewCondition(crew, conditionTypeRestriction); c == nil || c.Reason != reasonOutsideMoot {
		t.Errorf("condition %+v", c)
	}
}

func findCrewCondition(crew *kubemootv1alpha1.Crew, t string) *metav1.Condition {
	for i := range crew.Status.Conditions {
		if crew.Status.Conditions[i].Type == t {
			return &crew.Status.Conditions[i]
		}
	}
	return nil
}
