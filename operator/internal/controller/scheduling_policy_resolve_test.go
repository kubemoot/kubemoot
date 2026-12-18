package controller

import (
	"context"
	"os"
	"sort"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/yaml"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const (
	resolveNS        = "resolve-ns"
	resolveCrew      = "scribe"
	resolveOtherCrew = "editor"
	resolvePolicy    = "shared-scheduling"
	resolveArchetype = "resolve-panel"
)

// crewNamingPolicy is a Crew of the namespace that names a scheduling policy.
func crewNamingPolicy(ns, crew, policy string) *kubemootv1alpha1.Crew {
	return &kubemootv1alpha1.Crew{
		ObjectMeta: metav1.ObjectMeta{Name: crew, Namespace: ns},
		Spec:       kubemootv1alpha1.CrewSpec{SchedulingPolicyRef: policy},
	}
}

func policyWithBias(name, ns, bias string) *kubemootv1alpha1.CrewSchedulingPolicy {
	return &kubemootv1alpha1.CrewSchedulingPolicy{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns},
		Spec: kubemootv1alpha1.CrewSchedulingPolicySpec{
			Rules:       []kubemootv1alpha1.SchedulingRule{{Phase: phaseMulling}},
			QualityBias: map[string]string{"default": bias},
		}}
}

func archetypeWithScheduling(bias string) *kubemootv1alpha1.CrewArchetype {
	arch := &kubemootv1alpha1.CrewArchetype{ObjectMeta: metav1.ObjectMeta{Name: resolveArchetype}}
	if bias != "" {
		arch.Spec.Scheduling = &kubemootv1alpha1.CrewSchedulingPolicySpec{
			Rules:       []kubemootv1alpha1.SchedulingRule{{Phase: phaseMulling}},
			QualityBias: map[string]string{"default": bias},
		}
	}
	return arch
}

func resolveClient(t *testing.T, objs ...client.Object) client.Client {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := kubemootv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	return fake.NewClientBuilder().WithScheme(scheme).
		WithIndex(&kubemootv1alpha1.Crew{}, crewSchedulingPolicyRefIndex, crewPolicyRefValue).
		WithStatusSubresource(&kubemootv1alpha1.CrewSchedulingPolicy{}).WithObjects(objs...).Build()
}

func crewOnArchetype(name, policy string) *kubemootv1alpha1.Crew {
	c := crewNamingPolicy(resolveNS, name, policy)
	c.Spec.Archetype = &kubemootv1alpha1.CrewArchetypeRef{Name: resolveArchetype}
	return c
}

func resolveFor(t *testing.T, cli client.Client, crew string) resolvedScheduling {
	t.Helper()
	c := &kubemootv1alpha1.Crew{}
	if err := cli.Get(context.Background(), client.ObjectKey{Namespace: resolveNS, Name: crew}, c); err != nil {
		t.Fatal(err)
	}
	res, err := resolveSchedulingPolicy(context.Background(), cli, resolveNS, c)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func biasOf(res resolvedScheduling) string {
	if res.Policy == nil {
		return ""
	}
	return res.Policy.Spec.QualityBias["default"]
}

func TestResolutionPrefersTheNamedPolicyOverTheArchetypeDefault(t *testing.T) {
	cli := resolveClient(t, policyWithBias(resolvePolicy, resolveNS, "0.9"), archetypeWithScheduling("0.5"), crewOnArchetype(resolveCrew, resolvePolicy))
	res := resolveFor(t, cli, resolveCrew)
	if res.Reason != reasonSchedulingNamedPolicy || biasOf(res) != "0.9" || res.Policy.Name != resolvePolicy {
		t.Fatalf("got %s bias %q, want the named policy", res.Reason, biasOf(res))
	}
	if c := res.Condition(); c.Status != metav1.ConditionTrue || c.Type != kubemootv1alpha1.ConditionSchedulingPolicyResolved {
		t.Errorf("condition %+v", c)
	}
}

func TestResolutionFallsToTheArchetypeDefaultWhenNoPolicyIsNamed(t *testing.T) {
	cli := resolveClient(t, archetypeWithScheduling("0.5"), crewOnArchetype(resolveCrew, ""))
	res := resolveFor(t, cli, resolveCrew)
	if res.Reason != reasonSchedulingArchetypeDefault || biasOf(res) != "0.5" || res.Policy.Name != resolveArchetype {
		t.Fatalf("got %s bias %q, want the archetype default", res.Reason, biasOf(res))
	}
}

func TestResolutionFallsToTheInstallDefaultWhenTheArchetypeCarriesNone(t *testing.T) {
	cli := resolveClient(t, archetypeWithScheduling(""), crewOnArchetype(resolveCrew, ""))
	res := resolveFor(t, cli, resolveCrew)
	if res.Reason != reasonSchedulingInstallDefault || res.Policy != nil {
		t.Fatalf("got %s %+v, want the install default (no policy)", res.Reason, res.Policy)
	}
	if res.Condition().Status != metav1.ConditionTrue {
		t.Error("the install default is a resolved state")
	}
}

func TestResolutionInstallDefaultWhenTheArchetypeIsNotInstalled(t *testing.T) {
	cli := resolveClient(t, crewOnArchetype(resolveCrew, ""))
	if res := resolveFor(t, cli, resolveCrew); res.Reason != reasonSchedulingInstallDefault || res.Policy != nil {
		t.Fatalf("got %s, want the install default", res.Reason)
	}
}

func TestAMissingNamedPolicyIsFalseAndTheArchetypeDefaultApplies(t *testing.T) {
	cli := resolveClient(t, archetypeWithScheduling("0.5"), crewOnArchetype(resolveCrew, "gone"))
	res := resolveFor(t, cli, resolveCrew)
	c := res.Condition()
	if c.Status != metav1.ConditionFalse || c.Reason != reasonSchedulingPolicyNotFound || biasOf(res) != "0.5" {
		t.Fatalf("condition %+v bias %q, want False PolicyNotFound with the archetype default applying", c, biasOf(res))
	}
	if want := `CrewSchedulingPolicy "gone" is not in the crew's namespace; CrewArchetype "resolve-panel" carries a default scheduling policy, which applies`; c.Message != want {
		t.Errorf("message %q, want %q", c.Message, want)
	}
}

func TestAMissingNamedPolicyWithNoArchetypeDefaultFallsToTheInstallDefault(t *testing.T) {
	cli := resolveClient(t, archetypeWithScheduling(""), crewOnArchetype(resolveCrew, "gone"))
	res := resolveFor(t, cli, resolveCrew)
	if res.Condition().Reason != reasonSchedulingPolicyNotFound || res.Policy != nil {
		t.Fatalf("got %+v", res)
	}
}

func TestTwoCrewsShareOnePolicyAndNeitherNamesBackToTheOther(t *testing.T) {
	cli := resolveClient(t, policyWithBias(resolvePolicy, resolveNS, "0.7"),
		crewOnArchetype(resolveCrew, resolvePolicy), crewOnArchetype(resolveOtherCrew, resolvePolicy))
	for _, crew := range []string{resolveCrew, resolveOtherCrew} {
		if res := resolveFor(t, cli, crew); res.Reason != reasonSchedulingNamedPolicy || biasOf(res) != "0.7" {
			t.Errorf("%s: got %s bias %q", crew, res.Reason, biasOf(res))
		}
	}
}

func TestAnArchetypeChangeChangesWhatItsCrewsResolve(t *testing.T) {
	cli := resolveClient(t, archetypeWithScheduling("0.5"), crewOnArchetype(resolveCrew, ""))
	if got := biasOf(resolveFor(t, cli, resolveCrew)); got != "0.5" {
		t.Fatalf("before: %q", got)
	}
	arch := &kubemootv1alpha1.CrewArchetype{}
	if err := cli.Get(context.Background(), client.ObjectKey{Name: resolveArchetype}, arch); err != nil {
		t.Fatal(err)
	}
	arch.Spec.Scheduling.QualityBias["default"] = "0.8"
	if err := cli.Update(context.Background(), arch); err != nil {
		t.Fatal(err)
	}
	if got := biasOf(resolveFor(t, cli, resolveCrew)); got != "0.8" {
		t.Errorf("after: %q, want the edited archetype default", got)
	}
}

func TestAPolicyOfAnotherNamespaceIsNotFound(t *testing.T) {
	cli := resolveClient(t, policyWithBias(resolvePolicy, "elsewhere", "0.9"), crewOnArchetype(resolveCrew, resolvePolicy))
	if res := resolveFor(t, cli, resolveCrew); res.Reason != reasonSchedulingPolicyNotFound {
		t.Fatalf("got %s, want PolicyNotFound: the policy is in the crew's namespace only", res.Reason)
	}
}

func TestACrewlessAgentResolvesTheInstallDefault(t *testing.T) {
	cli := resolveClient(t)
	res, err := resolveAgentScheduling(context.Background(), cli, mkAgent("a", resolveNS, ""))
	if err != nil || res.Policy != nil || res.Reason != reasonSchedulingInstallDefault {
		t.Fatalf("got %+v %v", res, err)
	}
}

// An Agent's pick reads the same resolution: the crew's named policy, not any policy of the namespace.
func TestAgentPolicyIsTheCrewsResolvedPolicyNotAnyPolicyOfTheNamespace(t *testing.T) {
	cli := resolveClient(t, policyWithBias(resolvePolicy, resolveNS, "0.9"), policyWithBias("unused", resolveNS, "0.1"),
		crewOnArchetype(resolveCrew, resolvePolicy))
	r := &AgentReconciler{Client: cli}
	p := r.agentPolicy(context.Background(), mkAgent("a", resolveNS, resolveCrew))
	if p == nil || p.Name != resolvePolicy {
		t.Fatalf("got %+v", p)
	}
	if other := r.agentPolicy(context.Background(), mkAgent("b", resolveNS, "")); other != nil {
		t.Errorf("an agent with no crew has no policy, got %+v", other)
	}
}

func TestAPolicyChangeRequeuesEveryCrewThatNamesItAndNoOther(t *testing.T) {
	cli := resolveClient(t, crewOnArchetype(resolveCrew, resolvePolicy), crewOnArchetype(resolveOtherCrew, resolvePolicy),
		crewOnArchetype("bystander", "different"), crewOnArchetype("unnamed", ""))
	pol := policyWithBias(resolvePolicy, resolveNS, "0.5")
	reqs := mapCSPToCrewRequests(context.Background(), cli, pol)
	got := make([]string, 0, len(reqs))
	for _, r := range reqs {
		got = append(got, r.Name)
	}
	sort.Strings(got)
	if len(got) != 2 || got[0] != resolveOtherCrew || got[1] != resolveCrew {
		t.Errorf("requeued %v, want the two crews that name the policy", got)
	}
	if reqs := mapCSPToCrewRequests(context.Background(), cli, mkAgent("a", resolveNS, "x")); reqs != nil {
		t.Errorf("a non-policy maps to %v", reqs)
	}
}

func TestPolicyRefIndexValue(t *testing.T) {
	if got := crewPolicyRefValue(crewNamingPolicy(resolveNS, resolveCrew, resolvePolicy)); len(got) != 1 || got[0] != resolvePolicy {
		t.Errorf("got %v", got)
	}
	if got := crewPolicyRefValue(crewNamingPolicy(resolveNS, resolveCrew, "")); got != nil {
		t.Errorf("a crew naming none is not indexed, got %v", got)
	}
	if got := crewPolicyRefValue(&kubemootv1alpha1.Agent{}); got != nil {
		t.Errorf("a non-crew is not indexed, got %v", got)
	}
}

func TestTheCrewRecordsTheSchedulingPolicyResolvedCondition(t *testing.T) {
	cli := resolveClient(t, archetypeWithScheduling("0.5"), crewOnArchetype(resolveCrew, "gone"))
	crew := &kubemootv1alpha1.Crew{}
	if err := cli.Get(context.Background(), client.ObjectKey{Namespace: resolveNS, Name: resolveCrew}, crew); err != nil {
		t.Fatal(err)
	}
	crew.Generation = 3
	r := &CrewReconciler{Client: cli}
	if err := r.reconcileSchedulingPolicy(context.Background(), crew); err != nil {
		t.Fatal(err)
	}
	c := meta.FindStatusCondition(crew.Status.Conditions, kubemootv1alpha1.ConditionSchedulingPolicyResolved)
	if c == nil || c.Status != metav1.ConditionFalse || c.Reason != reasonSchedulingPolicyNotFound || c.ObservedGeneration != 3 {
		t.Fatalf("condition %+v", c)
	}
	crew.Spec.SchedulingPolicyRef = ""
	if err := r.reconcileSchedulingPolicy(context.Background(), crew); err != nil {
		t.Fatal(err)
	}
	c = meta.FindStatusCondition(crew.Status.Conditions, kubemootv1alpha1.ConditionSchedulingPolicyResolved)
	if c.Status != metav1.ConditionTrue || c.Reason != reasonSchedulingArchetypeDefault {
		t.Fatalf("after naming none: %+v", c)
	}
}

// A policy is validated against the archetype of each crew that names it, so one policy serves crews of
// different archetypes only while its phases are in every vocabulary.
func TestAPolicyIsValidatedAgainstTheArchetypesOfTheCrewsThatNameIt(t *testing.T) {
	pol := policyWithBias(resolvePolicy, resolveNS, "0.5")
	pol.Spec.Rules = []kubemootv1alpha1.SchedulingRule{{Phase: phaseMulling}, {Phase: "debate"}}
	panel := &kubemootv1alpha1.CrewArchetype{ObjectMeta: metav1.ObjectMeta{Name: resolveArchetype},
		Spec: kubemootv1alpha1.CrewArchetypeSpec{Phases: []kubemootv1alpha1.ArchetypePhase{{Name: phaseMulling}}}}
	cli := resolveClient(t, pol, panel, crewOnArchetype(resolveCrew, resolvePolicy))
	r := &CrewSchedulingPolicyReconciler{Client: cli}
	archs, err := r.archetypesOfPolicyCrews(context.Background(), pol)
	if err != nil || len(archs) != 1 || archs[0].name != resolveArchetype || archs[0].arch == nil {
		t.Fatalf("got %+v %v", archs, err)
	}
	if msg := policyPhaseValidationError(pol, archs[0].arch, archs[0].name); msg != `phase(s) not in archetype "resolve-panel" vocabulary: debate` {
		t.Errorf("message %q", msg)
	}
	// With no crew naming it, the namespace's default archetype is the one it is validated against.
	lone := policyWithBias("lone", resolveNS, "0.5")
	archs, err = r.archetypesOfPolicyCrews(context.Background(), lone)
	if err != nil || len(archs) != 1 || archs[0].name != fallbackCrewArchetype {
		t.Fatalf("got %+v %v", archs, err)
	}
}

// The panel archetype ships the shared default: tool-calling on mulling, speed on triage, a middle bias.
func TestThePanelArchetypeCarriesTheSharedSchedulingDefault(t *testing.T) {
	raw, err := os.ReadFile("../../chart/kubemoot-operator/archetypes/crew/panel/ARCHETYPE.md")
	if err != nil {
		t.Fatal(err)
	}
	front := strings.SplitN(strings.TrimPrefix(string(raw), "---\n"), "\n---\n", 2)[0]
	spec := &kubemootv1alpha1.CrewArchetypeSpec{}
	if err := yaml.Unmarshal([]byte(front), spec); err != nil {
		t.Fatal(err)
	}
	sched := spec.Scheduling
	if sched == nil || sched.QualityBias["default"] != "0.5" || len(sched.Rules) != 2 {
		t.Fatalf("scheduling %+v", sched)
	}
	mulling, triage := sched.Rules[0], sched.Rules[1]
	if mulling.Phase != phaseMulling || mulling.Require.MatchLabels["capability/tool-calling"] != "true" ||
		triage.Phase != phaseTriage || triage.PreferFaster != 50 {
		t.Errorf("rules %+v", sched.Rules)
	}
}

func TestAStatusOnlyPolicyUpdateEnqueuesNothingAndASpecChangeDoes(t *testing.T) {
	old := policyWithBias(resolvePolicy, resolveNS, "0.5")
	old.Generation = 1
	statusOnly := old.DeepCopy()
	statusOnly.Status.ValidationError = "checked again"
	if policySpecChanged.Update(event.UpdateEvent{ObjectOld: old, ObjectNew: statusOnly}) {
		t.Error("a status write of the policy must not requeue the crews and agents that name it")
	}
	edited := old.DeepCopy()
	edited.Generation = 2
	if !policySpecChanged.Update(event.UpdateEvent{ObjectOld: old, ObjectNew: edited}) {
		t.Error("a spec change must pass")
	}
	cli := resolveClient(t, crewOnArchetype(resolveCrew, resolvePolicy), crewOnArchetype("bystander", ""))
	if got := mapCSPToCrewRequests(context.Background(), cli, edited); len(got) != 1 || got[0].Name != resolveCrew {
		t.Errorf("a spec change enqueues the naming crews, got %v", got)
	}
}

func TestAnArchetypeChangeEnqueuesOnlyTheAgentsOfItsCrews(t *testing.T) {
	cli := propagationCluster(t)
	got := namesOfRequests(mapArchetypeToAgents(context.Background(), cli, &kubemootv1alpha1.CrewArchetype{ObjectMeta: metav1.ObjectMeta{Name: archChoir}}))
	if len(got) != 1 || got[0] != "a-other" {
		t.Errorf("agents on choir = %v, want only a-other", got)
	}
	got = namesOfRequests(mapArchetypeToAgents(context.Background(), cli, &kubemootv1alpha1.CrewArchetype{ObjectMeta: metav1.ObjectMeta{Name: archPanel}}))
	if len(got) != 2 {
		t.Errorf("agents on panel = %v, want the two", got)
	}
}

// A crew whose archetype is not installed does not hide what the other crews' archetypes found.
func TestAMissingArchetypeKeepsTheProblemsFoundForOtherCrews(t *testing.T) {
	pol := policyWithBias(resolvePolicy, resolveNS, "0.5")
	pol.Spec.Rules = []kubemootv1alpha1.SchedulingRule{{Phase: "debate"}}
	panel := &kubemootv1alpha1.CrewArchetype{ObjectMeta: metav1.ObjectMeta{Name: resolveArchetype},
		Spec: kubemootv1alpha1.CrewArchetypeSpec{Phases: []kubemootv1alpha1.ArchetypePhase{{Name: phaseMulling}}}}
	gone := crewOnArchetype("other", resolvePolicy)
	gone.Spec.Archetype.Name = "not-installed"
	cli := resolveClient(t, pol, panel, crewOnArchetype(resolveCrew, resolvePolicy), gone)
	r := &CrewSchedulingPolicyReconciler{Client: cli}
	if _, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: client.ObjectKeyFromObject(pol)}); err != nil {
		t.Fatal(err)
	}
	got := &kubemootv1alpha1.CrewSchedulingPolicy{}
	if err := cli.Get(context.Background(), client.ObjectKeyFromObject(pol), got); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`not in archetype "resolve-panel" vocabulary: debate`, `CrewArchetype "not-installed" not found`} {
		if !strings.Contains(got.Status.ValidationError, want) {
			t.Errorf("validationError %q lacks %q", got.Status.ValidationError, want)
		}
	}
}
