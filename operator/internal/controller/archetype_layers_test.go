package controller

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/promptlayers"
)

const (
	layerMootArchetype = "moot-archetype"
	layerCrewArchetype = "crew-archetype"
	archBallot         = "ballot"
	archCrew           = "choir"
	roleSinger         = "singer"
	roleConductor      = "conductor"
	fileOpening        = "opening.md"
	fileManner         = "manner.md"
)

func archetypeModule(name, layer, archetype, role, file, content string) *kubemootv1alpha1.PromptModule {
	pm := layered(testOpNS, name, layer, file, content)
	pm.Labels[labelArchetype] = archetype
	if role != "" {
		pm.Labels[annoRole] = role
	}
	return pm
}

func archetypeAgent(role string) *kubemootv1alpha1.Agent {
	a := layerAgentObj("crew-persona")
	a.Labels = map[string]string{labelCrew: archCrew}
	a.Spec.DiscussRole = role
	return a
}

func archetypeCrew(archetype string) *kubemootv1alpha1.Crew {
	crew := &kubemootv1alpha1.Crew{ObjectMeta: metav1.ObjectMeta{Name: archCrew, Namespace: layerNS}}
	if archetype != "" {
		crew.Spec.Archetype = &kubemootv1alpha1.CrewArchetypeRef{Name: archetype}
	}
	return crew
}

func ballotArchetype(roles ...string) *kubemootv1alpha1.CrewArchetype {
	a := &kubemootv1alpha1.CrewArchetype{ObjectMeta: metav1.ObjectMeta{Name: archBallot}}
	for _, r := range roles {
		a.Spec.Roles = append(a.Spec.Roles, kubemootv1alpha1.ArchetypeRole{Name: r})
	}
	return a
}

// archetypeFixture is a crew choir on the ballot archetype with one file in every layer.
func archetypeFixture(t *testing.T, extra ...client.Object) *AgentReconciler {
	t.Helper()
	objs := make([]client.Object, 0, 11+len(extra))
	objs = append(objs,
		archetypeCrew(archBallot),
		ballotArchetype(roleConductor),
		&kubemootv1alpha1.MootArchetype{ObjectMeta: metav1.ObjectMeta{Name: fallbackMootArchetype}},
		layered(testOpNS, "base-careful", "base", "careful.md", "base careful"),
		archetypeModule("commons-asking", layerMootArchetype, fallbackMootArchetype, "", "asking.md", "moot archetype asking"),
		layered(layerNS, "moot-rules", "moot", "moot.md", "moot rules"),
		archetypeModule("ballot-part", layerCrewArchetype, archBallot, "", "part.md", "crew archetype part"),
		archetypeModule("ballot-open", layerCrewArchetype, archBallot, roleConductor, fileOpening, "conductor opening"),
		archetypeModule("ballot-sing", layerCrewArchetype, archBallot, roleSinger, "sing.md", "singer only"),
		archetypeModule("other-part", layerCrewArchetype, "other", "", "other.md", "another archetype"),
		layered(layerNS, "crew-persona", "crew", "persona.md", "crew persona"),
		withAgentLabel(layered(layerNS, "agent-own", "agent", "own.md", "agent own"), layerAgent),
	)
	return layerReconciler(t, append(objs, extra...)...)
}

func TestTheArchetypeLayersJoinInOrderWithTheAgentsRoleFiles(t *testing.T) {
	agent := archetypeAgent(roleConductor)
	r := archetypeFixture(t, agent)
	got, err := r.assemblePolicyPrompts(context.Background(), agent)
	if err != nil {
		t.Fatal(err)
	}
	want := "base careful\n\nmoot archetype asking\n\nmoot rules\n\ncrew archetype part\n\nconductor opening\n\ncrew persona\n\nagent own"
	if got[keySystemTxt] != want {
		t.Fatalf("system.txt = %q, want %q", got[keySystemTxt], want)
	}
	var sources map[string]promptlayers.Source
	if err := json.Unmarshal([]byte(got[promptlayers.LayersKey]), &sources); err != nil {
		t.Fatal(err)
	}
	if s := sources[fileOpening]; s.Layer != layerCrewArchetype || s.Role != roleConductor {
		t.Errorf("layers.json names the role file as %+v", s)
	}
	if s := sources["asking.md"]; s.Layer != layerMootArchetype {
		t.Errorf("layers.json names the moot archetype file as %+v", s)
	}
}

func TestAnAgentWithAnotherRoleTakesOnlyTheRolelessFiles(t *testing.T) {
	agent := archetypeAgent(roleSinger)
	r := archetypeFixture(t, agent)
	got, err := r.assemblePolicyPrompts(context.Background(), agent)
	if err != nil {
		t.Fatal(err)
	}
	if want := "base careful\n\nmoot archetype asking\n\nmoot rules\n\ncrew archetype part\n\nsinger only\n\ncrew persona\n\nagent own"; got[keySystemTxt] != want {
		t.Fatalf("system.txt = %q, want %q", got[keySystemTxt], want)
	}
}

func TestACrewFileReplacesAnArchetypeFileAndARoleFileReplacesARolelessOne(t *testing.T) {
	agent := archetypeAgent(roleConductor)
	agent.Spec.PromptRefs = append(agent.Spec.PromptRefs, "crew-opening")
	r := archetypeFixture(t, agent,
		layered(layerNS, "crew-opening", "crew", fileOpening, "crew opening"),
		archetypeModule("ballot-manner", layerCrewArchetype, archBallot, "", fileManner, "general manner"),
		archetypeModule("ballot-manner-role", layerCrewArchetype, archBallot, roleConductor, fileManner, "conductor manner"),
	)
	got, err := r.assemblePolicyPrompts(context.Background(), agent)
	if err != nil {
		t.Fatal(err)
	}
	system := got[keySystemTxt]
	for _, replaced := range []string{"general manner", "conductor opening"} {
		if strings.Contains(system, replaced) {
			t.Errorf("%q must be replaced, system.txt = %q", replaced, system)
		}
	}
	for _, kept := range []string{"conductor manner", "crew opening"} {
		if !strings.Contains(system, kept) {
			t.Errorf("%q must stay, system.txt = %q", kept, system)
		}
	}
}

func TestAnUnknownRoleGetsACondition(t *testing.T) {
	agent := archetypeAgent(roleSinger)
	r := archetypeFixture(t, agent)
	if err := r.syncBasePromptCondition(context.Background(), agent); err != nil {
		t.Fatal(err)
	}
	c := meta.FindStatusCondition(agent.Status.Conditions, ConditionArchetypeRole)
	if c == nil || c.Status != metav1.ConditionFalse || c.Reason != reasonArchetypeRoleUnknown {
		t.Fatalf("condition = %+v, want False ArchetypeRoleUnknown", c)
	}
	agent.Spec.DiscussRole = roleConductor
	if err := r.syncBasePromptCondition(context.Background(), agent); err != nil {
		t.Fatal(err)
	}
	if meta.FindStatusCondition(agent.Status.Conditions, ConditionArchetypeRole) != nil {
		t.Fatal("a declared role clears the condition")
	}
}

func TestAnAgentWithNoRoleOrNoArchetypeGetsNoRoleCondition(t *testing.T) {
	agent := archetypeAgent("")
	r := archetypeFixture(t, agent)
	if err := r.syncBasePromptCondition(context.Background(), agent); err != nil {
		t.Fatal(err)
	}
	if meta.FindStatusCondition(agent.Status.Conditions, ConditionArchetypeRole) != nil {
		t.Fatal("an agent with no discussRole takes only the role-less files and gets no condition")
	}
	bare := layerAgentObj()
	bare.Spec.DiscussRole = roleSinger
	r = layerReconciler(t, bare)
	if err := r.syncBasePromptCondition(context.Background(), bare); err != nil {
		t.Fatal(err)
	}
	if meta.FindStatusCondition(bare.Status.Conditions, ConditionArchetypeRole) != nil {
		t.Fatal("an archetype that is not installed gives no role condition")
	}
}

func TestAnAgentWithNoCrewTakesTheInstallDefaults(t *testing.T) {
	bare := layerAgentObj()
	r := layerReconciler(t, bare,
		&kubemootv1alpha1.MootArchetype{ObjectMeta: metav1.ObjectMeta{Name: fallbackMootArchetype}},
		&kubemootv1alpha1.CrewArchetype{ObjectMeta: metav1.ObjectMeta{Name: fallbackCrewArchetype}},
		archetypeModule("commons-asking", layerMootArchetype, fallbackMootArchetype, "", "asking.md", "moot archetype asking"),
		archetypeModule("panel-part", layerCrewArchetype, fallbackCrewArchetype, "", "part.md", "panel part"),
	)
	got, err := r.assemblePolicyPrompts(context.Background(), bare)
	if err != nil {
		t.Fatal(err)
	}
	if want := "moot archetype asking\n\npanel part"; got[keySystemTxt] != want {
		t.Fatalf("system.txt = %q, want %q", got[keySystemTxt], want)
	}
}

func TestAnArchetypeThatIsNotInstalledAddsNoFilesWhateverModulesCarryItsName(t *testing.T) {
	agent := archetypeAgent(roleConductor)
	// The crew names a CrewArchetype and the default MootArchetype has no resource; modules labelled with both names exist.
	r := layerReconciler(t, agent, archetypeCrew(archBallot),
		archetypeModule("commons-asking", layerMootArchetype, fallbackMootArchetype, "", "asking.md", "moot archetype asking"),
		archetypeModule("ballot-part", layerCrewArchetype, archBallot, "", "part.md", "crew archetype part"),
		layered(layerNS, "crew-persona", "crew", "persona.md", "crew persona"))
	got, err := r.assemblePolicyPrompts(context.Background(), agent)
	if err != nil {
		t.Fatal(err)
	}
	if want := "crew persona"; got[keySystemTxt] != want {
		t.Fatalf("system.txt = %q, want %q: the archetype files must not reach the agent", got[keySystemTxt], want)
	}
}
