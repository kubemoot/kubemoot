package webhook

import (
	"context"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	aiv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const (
	pmCrewArchetypeLayer = "crew-archetype"
	pmMootArchetypeLayer = "moot-archetype"
	pmArchetypeName      = "ballot"
	pmSignalsOnFile      = "---\nsignals: [agree, block]\n---\nVote."
)

func archetypePM(name, layer, archetype, content string) *aiv1alpha1.PromptModule {
	m := pm("kubemoot", name, "vote.md", "", layer, content)
	m.Labels[labelArchetype] = archetype
	return m
}

func archetypeValidator(t *testing.T, signals ...string) *PromptModuleValidator {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := aiv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	arch := &aiv1alpha1.CrewArchetype{ObjectMeta: metav1.ObjectMeta{Name: pmArchetypeName}}
	for _, s := range signals {
		arch.Spec.Signals = append(arch.Spec.Signals, aiv1alpha1.ArchetypeSignal{Name: s, Meaning: "m"})
	}
	cli := fake.NewClientBuilder().WithScheme(scheme).WithObjects(arch).Build()
	return &PromptModuleValidator{Base: cli, BaseNamespace: pmBaseNS}
}

func TestPromptModuleWebhookAcceptsSignalsTheCrewArchetypeDeclares(t *testing.T) {
	v := archetypeValidator(t, "agree", "block", "concern")
	for name, m := range map[string]*aiv1alpha1.PromptModule{
		"every signal declared":   archetypePM("a", pmCrewArchetypeLayer, pmArchetypeName, pmSignalsOnFile),
		"no signals named":        archetypePM("b", pmCrewArchetypeLayer, pmArchetypeName, "Vote."),
		"an archetype not there":  archetypePM("c", pmCrewArchetypeLayer, "later", pmSignalsOnFile),
		"a crew layer file":       pm("crew", "d", "vote.md", "", "crew", pmSignalsOnFile),
		"a moot archetype no sig": archetypePM("e", pmMootArchetypeLayer, pmArchetypeName, "Ask."),
	} {
		if _, err := v.ValidateCreate(context.Background(), m); err != nil {
			t.Errorf("%s refused: %v", name, err)
		}
	}
}

func TestPromptModuleWebhookRefusesASignalTheArchetypeDoesNotDeclare(t *testing.T) {
	v := archetypeValidator(t, "agree")
	for name, m := range map[string]*aiv1alpha1.PromptModule{
		"a crew archetype file": archetypePM("a", pmCrewArchetypeLayer, pmArchetypeName, pmSignalsOnFile),
		"a moot archetype file": archetypePM("b", pmMootArchetypeLayer, pmArchetypeName, "---\nsignals: [agree]\n---\nAsk."),
	} {
		_, err := v.ValidateCreate(context.Background(), m)
		if err == nil || !strings.Contains(err.Error(), "does not declare") {
			t.Errorf("%s: want a refusal naming the undeclared signal, got %v", name, err)
		}
	}
	if _, err := v.ValidateUpdate(context.Background(), nil, archetypePM("c", pmCrewArchetypeLayer, pmArchetypeName, pmSignalsOnFile)); err == nil {
		t.Error("an update is checked like a create")
	}
}

func TestPromptModuleWebhookNeedsAReaderForTheArchetypes(t *testing.T) {
	v := &PromptModuleValidator{}
	if _, err := v.ValidateCreate(context.Background(), archetypePM("a", pmCrewArchetypeLayer, pmArchetypeName, pmSignalsOnFile)); err == nil {
		t.Error("a signal check with no reader must fail, not pass vacuously")
	}
}
