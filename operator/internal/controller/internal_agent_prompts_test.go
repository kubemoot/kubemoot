package controller

import (
	"context"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const (
	testOpNS        = "kubemoot-system"
	testCrewNS      = "crew-a"
	defaultOnboard  = "DEFAULT ONBOARDING " + markerOnboarding
	defaultRtfm     = "DEFAULT RTFM " + markerRtfm
	crewOverrideTxt = "CREW OVERRIDE " + markerOnboarding
)

func module(ns, name string, order int32, content string) *kubemootv1alpha1.PromptModule {
	return &kubemootv1alpha1.PromptModule{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns},
		Spec:       kubemootv1alpha1.PromptModuleSpec{Order: order, Content: content},
	}
}

func promptFor(t *testing.T, agent *kubemootv1alpha1.Agent, objs ...client.Object) string {
	t.Helper()
	t.Setenv("OPERATOR_NAMESPACE", testOpNS)
	scheme := runtime.NewScheme()
	if err := kubemootv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	r := &AgentReconciler{Client: fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).Build(), Scheme: scheme}
	out, err := r.assembleSystemPrompt(context.Background(), agent)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func internalAgent(env string, refs ...string) *kubemootv1alpha1.Agent {
	a := &kubemootv1alpha1.Agent{ObjectMeta: metav1.ObjectMeta{Name: "onboarder", Namespace: testCrewNS}}
	a.Spec.PromptRefs = refs
	if env != "" {
		a.Spec.Deployment = &kubemootv1alpha1.DeploymentConfig{Env: []corev1.EnvVar{{Name: env, Value: valueTrue}}}
	}
	return a
}

// An agent that exists before the upgrade, with onboarding mode and no module of its own,
// gets the default module.
func TestInternalAgentGetsTheDefaultModule(t *testing.T) {
	defaults := []client.Object{module(testOpNS, moduleOnboarding, 30, defaultOnboard), module(testOpNS, moduleRtfm, 30, defaultRtfm)}
	if got := promptFor(t, internalAgent(envOnboardingMode), defaults...); got != defaultOnboard {
		t.Errorf("onboarding agent prompt = %q", got)
	}
	if got := promptFor(t, internalAgent(envRtfmMode), defaults...); got != defaultRtfm {
		t.Errorf("rtfm agent prompt = %q", got)
	}
	annotated := internalAgent("")
	annotated.Annotations = map[string]string{annoRtfmMode: valueTrue}
	if got := promptFor(t, annotated, defaults...); got != defaultRtfm {
		t.Errorf("annotated rtfm agent prompt = %q", got)
	}
}

// A module of the agent's own that speaks to the marker replaces the default.
func TestInternalAgentOverrideKeepsTheCrewsModule(t *testing.T) {
	got := promptFor(t, internalAgent(envOnboardingMode, "crew-onboarding", "identity"),
		module(testOpNS, moduleOnboarding, 30, defaultOnboard),
		module(testCrewNS, "crew-onboarding", 30, crewOverrideTxt),
		module(testCrewNS, "identity", 10, "IDENTITY"))
	if got != "IDENTITY\n\n"+crewOverrideTxt {
		t.Errorf("prompt = %q", got)
	}
	if strings.Contains(got, "DEFAULT") {
		t.Error("the default must not join a module that answers the marker")
	}
}

// A module that does not speak to the marker does not count as an override; the default joins it by order.
func TestInternalAgentKeepsItsOtherModulesBesideTheDefault(t *testing.T) {
	got := promptFor(t, internalAgent(envOnboardingMode, "identity"),
		module(testOpNS, moduleOnboarding, 30, defaultOnboard), module(testCrewNS, "identity", 10, "IDENTITY"))
	if got != "IDENTITY\n\n"+defaultOnboard {
		t.Errorf("prompt = %q", got)
	}
}

// With the internal agent disabled in the chart there is no default module, and an ordinary
// agent never gets one.
func TestNoDefaultModuleWhenDisabledOrNotInternal(t *testing.T) {
	if got := promptFor(t, internalAgent(envOnboardingMode)); got != "" {
		t.Errorf("disabled: prompt = %q", got)
	}
	if got := promptFor(t, internalAgent("", "identity"), module(testOpNS, moduleOnboarding, 30, defaultOnboard),
		module(testCrewNS, "identity", 10, "IDENTITY")); got != "IDENTITY" {
		t.Errorf("ordinary agent prompt = %q", got)
	}
}

// The coordinator hint follows the chart: the operator passes the switch on only when it has it.
func TestCoordinatorOnboardingEnabledFollowsTheChart(t *testing.T) {
	t.Setenv(envOnboardingEnabled, valueTrue)
	if env := onboardingEnabledEnvVars(); len(env) != 1 || env[0].Name != envOnboardingEnabled || env[0].Value != valueTrue {
		t.Errorf("enabled: env = %v", env)
	}
	t.Setenv(envOnboardingEnabled, "")
	if env := onboardingEnabledEnvVars(); len(env) != 0 {
		t.Errorf("disabled: env = %v", env)
	}
}
