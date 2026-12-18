package controller

import (
	"context"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const (
	archPanel  = "panel"
	archChoir  = "choir"
	archNamed  = "ballot"
	archListed = "debate"
)

func mootNaming(name string, allowed ...string) *kubemootv1alpha1.Moot {
	m := &kubemootv1alpha1.Moot{ObjectMeta: metav1.ObjectMeta{Name: "m"}}
	if name != "" {
		m.Spec.Archetype = &kubemootv1alpha1.MootArchetypeRef{Name: name}
	}
	m.Spec.AllowedCrewArchetypes = allowed
	return m
}

func crewNaming(name string) *kubemootv1alpha1.Crew {
	c := &kubemootv1alpha1.Crew{}
	if name != "" {
		c.Spec.Archetype = &kubemootv1alpha1.CrewArchetypeRef{Name: name}
	}
	return c
}

func TestTheInstallDefaultsComeFromTheChartValuesElseTheShippedNames(t *testing.T) {
	if defaultMootArchetypeName() != fallbackMootArchetype || defaultCrewArchetypeName() != archPanel {
		t.Fatalf("with no variable the defaults are %q and %q", defaultMootArchetypeName(), defaultCrewArchetypeName())
	}
	t.Setenv(envDefaultMootArchetype, "town")
	t.Setenv(envDefaultCrewArchetype, archChoir)
	if defaultMootArchetypeName() != "town" || defaultCrewArchetypeName() != archChoir {
		t.Fatalf("the chart values are not read: %q %q", defaultMootArchetypeName(), defaultCrewArchetypeName())
	}
}

func TestChooseMootArchetype(t *testing.T) {
	if got := chooseMootArchetype(mootNaming(archNamed)); got.Name != archNamed || got.Defaulted {
		t.Errorf("a Moot that names one: %+v", got)
	}
	for name, moot := range map[string]*kubemootv1alpha1.Moot{"names none": mootNaming(""), "is nil": nil} {
		if got := chooseMootArchetype(moot); got.Name != fallbackMootArchetype || !got.Defaulted {
			t.Errorf("a Moot that %s takes the default: %+v", name, got)
		}
	}
}

func TestChooseCrewArchetype(t *testing.T) {
	cases := map[string]struct {
		crew     *kubemootv1alpha1.Crew
		moot     *kubemootv1alpha1.Moot
		want     string
		defaults bool
		refused  string
	}{
		"named, no Moot list":           {crewNaming(archNamed), mootNaming(""), archNamed, false, ""},
		"named, the Moot lists it":      {crewNaming(archNamed), mootNaming("", archNamed), archNamed, false, ""},
		"named, the Moot does not":      {crewNaming(archNamed), mootNaming("", archListed), archListed, false, archNamed},
		"named, the list allows panel":  {crewNaming(archNamed), mootNaming("", archListed, archPanel), archPanel, false, archNamed},
		"none named":                    {crewNaming(""), mootNaming(""), archPanel, true, ""},
		"none named, list omits panel":  {crewNaming(""), mootNaming("", archListed), archListed, true, ""},
		"no crew":                       {nil, mootNaming(""), archPanel, true, ""},
		"no crew and no Moot":           {nil, nil, archPanel, true, ""},
		"named, no Moot at all":         {crewNaming(archNamed), nil, archNamed, false, ""},
		"an empty list allows anything": {crewNaming(archNamed), mootNaming("", []string{}...), archNamed, false, ""},
	}
	for name, c := range cases {
		got := chooseCrewArchetype(c.crew, c.moot)
		if got.Name != c.want || got.Defaulted != c.defaults || got.Refused != c.refused {
			t.Errorf("%s: got %+v, want name %q defaulted %v refused %q", name, got, c.want, c.defaults, c.refused)
		}
	}
}

func TestArchetypeConditionSaysWhyAnArchetypeApplies(t *testing.T) {
	cases := map[string]struct {
		choice archetypeChoice
		found  bool
		status metav1.ConditionStatus
		reason string
	}{
		"named":       {archetypeChoice{Name: archNamed}, true, metav1.ConditionTrue, reasonArchetypeNamed},
		"defaulted":   {archetypeChoice{Name: archPanel, Defaulted: true}, true, metav1.ConditionTrue, reasonArchetypeDefaulted},
		"not allowed": {archetypeChoice{Name: archListed, Refused: archNamed}, true, metav1.ConditionFalse, reasonArchetypeNotAllowed},
		"not found":   {archetypeChoice{Name: archNamed}, false, metav1.ConditionFalse, reasonArchetypeNotFound},
	}
	for name, c := range cases {
		got := archetypeCondition(c.choice, c.found, "CrewArchetype")
		if got.Status != c.status || got.Reason != c.reason || got.Message == "" {
			t.Errorf("%s: %+v", name, got)
		}
	}
	if msg := archetypeCondition(archetypeChoice{Name: archPanel, Defaulted: true}, true, "CrewArchetype").Message; !strings.Contains(msg, "name one") {
		t.Errorf("the defaulted condition recommends naming one: %q", msg)
	}
}

func TestCrewArchetypeForResolvesThroughTheCrewAndTheMoot(t *testing.T) {
	moot := mootNaming("", archListed)
	moot.Status.Namespace = layerNS
	r := reviewTestReconciler(t, moot, ballotArchetype(), &kubemootv1alpha1.CrewArchetype{ObjectMeta: metav1.ObjectMeta{Name: archListed}})
	arch, choice, _ := crewArchetypeFor(context.Background(), r.Client, layerNS, crewNaming(archNamed))
	if arch == nil || arch.Name != archListed || choice.Refused != archNamed {
		t.Fatalf("a crew the Moot does not allow runs on the Moot's default: %v %+v", arch, choice)
	}
	if arch, _, _ := crewArchetypeFor(context.Background(), r.Client, "elsewhere", crewNaming(archNamed)); arch == nil || arch.Name != archNamed {
		t.Fatalf("a namespace with no Moot lets the crew name any: %v", arch)
	}
	if arch, choice, _ := crewArchetypeFor(context.Background(), r.Client, "elsewhere", crewNaming("missing")); arch != nil || choice.Name != "missing" {
		t.Fatalf("an archetype that is not installed resolves to nil: %v %+v", arch, choice)
	}
}

func TestOnlyTheMootsArchetypeSaysWhatACrewMayRecruit(t *testing.T) {
	moot := mootNaming(archNamed)
	moot.Status.Namespace = layerNS
	named := &kubemootv1alpha1.MootArchetype{ObjectMeta: metav1.ObjectMeta{Name: archNamed},
		Spec: kubemootv1alpha1.MootArchetypeSpec{Recruit: &kubemootv1alpha1.ArchetypeRecruit{Scope: kubemootv1alpha1.ArchetypeRecruitBoth}}}
	r := reviewTestReconciler(t, moot, named, archetypeAllowing(kubemootv1alpha1.ArchetypeRecruitScope(kubemootv1alpha1.RecruitScopeAgent)))
	got, _ := mootArchetypeFor(context.Background(), r.Client, layerNS)
	if got == nil || got.Spec.Recruit.Scope != kubemootv1alpha1.ArchetypeRecruitBoth {
		t.Fatalf("the namespace's Moot names %s: %+v", archNamed, got)
	}
	if got, _ := mootArchetypeFor(context.Background(), r.Client, "elsewhere"); got == nil || got.Name != fallbackMootArchetype {
		t.Fatalf("a namespace with no Moot takes the default: %+v", got)
	}
}

func TestCrewRecordsTheArchetypeItRunsOn(t *testing.T) {
	moot := mootNaming("")
	r := reviewTestReconciler(t, ballotArchetype(), &kubemootv1alpha1.CrewArchetype{ObjectMeta: metav1.ObjectMeta{Name: fallbackCrewArchetype}})
	cases := map[string]struct {
		crew   *kubemootv1alpha1.Crew
		moot   *kubemootv1alpha1.Moot
		reason string
		status metav1.ConditionStatus
		want   string // status.archetype: the archetype that applies, empty when it is not installed
	}{
		"names an installed archetype":     {crewNaming(archNamed), moot, reasonArchetypeNamed, metav1.ConditionTrue, archNamed},
		"names none, and is told to name":  {crewNaming(""), moot, reasonArchetypeDefaulted, metav1.ConditionTrue, fallbackCrewArchetype},
		"names one that is not installed":  {crewNaming("missing"), moot, reasonArchetypeNotFound, metav1.ConditionFalse, ""},
		"names one the Moot does not list": {crewNaming(archNamed), mootNaming("", archListed), reasonArchetypeNotAllowed, metav1.ConditionFalse, ""},
	}
	for name, c := range cases {
		if err := (&CrewReconciler{Client: r.Client}).reconcileArchetype(context.Background(), c.crew, c.moot); err != nil {
			t.Fatal(err)
		}
		if got := findCondition(c.crew.Status.Conditions); got == nil || got.Reason != c.reason || got.Status != c.status {
			t.Errorf("a crew that %s: %+v, want %s %s", name, got, c.status, c.reason)
		}
		if c.crew.Status.Archetype != c.want {
			t.Errorf("a crew that %s: status.archetype %q, want %q", name, c.crew.Status.Archetype, c.want)
		}
	}
}

func TestARefusedCrewReportsTheMootsInstalledDefaultInStatus(t *testing.T) {
	r := reviewTestReconciler(t, ballotArchetype(), &kubemootv1alpha1.CrewArchetype{ObjectMeta: metav1.ObjectMeta{Name: archListed}})
	crew := crewNaming(archNamed)
	if err := (&CrewReconciler{Client: r.Client}).reconcileArchetype(context.Background(), crew, mootNaming("", archListed)); err != nil {
		t.Fatal(err)
	}
	if c := findCondition(crew.Status.Conditions); c == nil || c.Reason != reasonArchetypeNotAllowed {
		t.Fatalf("a refused crew is told so: %+v", c)
	}
	if crew.Status.Archetype != archListed {
		t.Errorf("a refused crew reports the Moot's default that applies, %q: %q", archListed, crew.Status.Archetype)
	}
}

func TestMootRecordsTheArchetypeItRunsOn(t *testing.T) {
	r := reviewTestReconciler(t, &kubemootv1alpha1.MootArchetype{ObjectMeta: metav1.ObjectMeta{Name: fallbackMootArchetype}})
	moot := mootNaming("")
	if err := (&MootReconciler{Client: r.Client}).reportArchetype(context.Background(), moot); err != nil {
		t.Fatal(err)
	}
	if c := findCondition(moot.Status.Conditions); c == nil || c.Reason != reasonArchetypeDefaulted {
		t.Errorf("a Moot that names none is told so: %+v", c)
	}
	if moot.Status.Archetype != fallbackMootArchetype {
		t.Errorf("a Moot that names none reports the default that applies: %q", moot.Status.Archetype)
	}
	named := mootNaming(archNamed)
	if err := (&MootReconciler{Client: r.Client}).reportArchetype(context.Background(), named); err != nil {
		t.Fatal(err)
	}
	if c := findCondition(named.Status.Conditions); c == nil || c.Reason != reasonArchetypeNotFound {
		t.Errorf("a Moot that names an archetype that is not installed: %+v", c)
	}
	if named.Status.Archetype != "" {
		t.Errorf("a Moot whose archetype is not installed reports none: %q", named.Status.Archetype)
	}
}

func findCondition(conds []metav1.Condition) *metav1.Condition {
	for i := range conds {
		if conds[i].Type == kubemootv1alpha1.ConditionArchetypeResolved {
			return &conds[i]
		}
	}
	return nil
}

func TestResolvedArchetypeNameIsEmptyWhenNothingResolves(t *testing.T) {
	if got := resolvedArchetypeName(archetypeChoice{Name: archNamed}, true); got != archNamed {
		t.Errorf("an installed archetype is named: %q", got)
	}
	if got := resolvedArchetypeName(archetypeChoice{Name: archListed, Refused: archNamed}, true); got != archListed {
		t.Errorf("a refused crew archetype reports the Moot's default that applies: %q", got)
	}
	if got := resolvedArchetypeName(archetypeChoice{Name: archNamed}, false); got != "" {
		t.Errorf("an archetype that is not installed is not named: %q", got)
	}
}
