package controller

import (
	"context"
	"errors"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// answering marks a module as the crew's replacement for a kind of internal agent.
func answering(pm *kubemootv1alpha1.PromptModule, kind string) *kubemootv1alpha1.PromptModule {
	pm.Labels = map[string]string{labelAnswers: kind}
	return pm
}

const (
	testOpNS         = "kubemoot-system"
	markerOnboarding = "[TOOL GAP]"
	markerRtfm       = "[INDEX DOCS]"
	testCrewNS       = "crew-a"
	defaultOnboard   = "DEFAULT ONBOARDING " + markerOnboarding
	defaultRtfm      = "DEFAULT RTFM " + markerRtfm
	crewOverrideTxt  = "CREW OVERRIDE " + markerOnboarding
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
		answering(module(testCrewNS, "crew-onboarding", 30, crewOverrideTxt), kindOnboarding),
		module(testCrewNS, "identity", 10, "IDENTITY"))
	if got != "IDENTITY\n\n"+crewOverrideTxt {
		t.Errorf("prompt = %q", got)
	}
	if strings.Contains(got, "DEFAULT") {
		t.Error("the default must not join a module that answers the marker")
	}
}

// A module that only mentions a marker is not an override: the default joins it by order, and
// a module labelled for the other kind does not replace this one.
func TestInternalAgentOverrideIsTheLabelNotTheMarker(t *testing.T) {
	mention := module(testCrewNS, "identity", 10, "IDENTITY mentions "+markerOnboarding)
	got := promptFor(t, internalAgent(envOnboardingMode, "identity"), module(testOpNS, moduleOnboarding, 30, defaultOnboard), mention)
	if got != mention.Spec.Content+"\n\n"+defaultOnboard {
		t.Errorf("prompt = %q", got)
	}
	other := answering(module(testCrewNS, "docs", 10, "DOCS"), kindRtfm)
	got = promptFor(t, internalAgent(envOnboardingMode, "docs"), module(testOpNS, moduleOnboarding, 30, defaultOnboard), other)
	if got != "DOCS\n\n"+defaultOnboard {
		t.Errorf("a module for the other kind replaced the default: %q", got)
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

func hintFor(t *testing.T, r *AgentReconciler, namespace string) []corev1.EnvVar {
	t.Helper()
	coordinator := &kubemootv1alpha1.Agent{ObjectMeta: metav1.ObjectMeta{Name: coordinatorAgentName, Namespace: namespace}}
	coordinator.Spec.DiscussRole = roleCoordinator
	ctx, err := r.withOnboardingHint(context.Background(), coordinator)
	if err != nil {
		t.Fatal(err)
	}
	return onboardingEnabledEnvVars(ctx)
}

// The hint follows the crew: on for a coordinator whose namespace has an onboarding-mode Agent.
func TestCoordinatorHintFollowsTheCrewsOnboardingAgent(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := kubemootv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	rtfmOnly := internalAgent(envRtfmMode)
	rtfmOnly.Namespace = "crew-b"
	r := &AgentReconciler{Client: fake.NewClientBuilder().WithScheme(scheme).WithObjects(internalAgent(envOnboardingMode), rtfmOnly).Build(), Scheme: scheme}
	if env := hintFor(t, r, testCrewNS); len(env) != 1 || env[0].Name != envOnboardingEnabled || env[0].Value != valueTrue {
		t.Errorf("crew with an onboarding agent: env = %v", env)
	}
	if env := hintFor(t, r, "crew-b"); len(env) != 0 {
		t.Errorf("crew with only an RTFM agent: env = %v", env)
	}
	if env := hintFor(t, r, "crew-c"); len(env) != 0 {
		t.Errorf("crew with no onboarding agent: env = %v", env)
	}
}

// A failed list is an error, not "no onboarding agent": the reconcile retries and the env is not dropped.
func TestCoordinatorHintListErrorIsReturned(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := kubemootv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	failing := fake.NewClientBuilder().WithScheme(scheme).WithInterceptorFuncs(interceptor.Funcs{
		List: func(context.Context, client.WithWatch, client.ObjectList, ...client.ListOption) error {
			return errors.New("apiserver unavailable")
		},
	}).Build()
	coordinator := &kubemootv1alpha1.Agent{ObjectMeta: metav1.ObjectMeta{Name: coordinatorAgentName, Namespace: testCrewNS}}
	coordinator.Spec.DiscussRole = roleCoordinator
	r := &AgentReconciler{Client: failing, Scheme: scheme}
	if _, err := r.withOnboardingHint(context.Background(), coordinator); err == nil {
		t.Fatal("a failed list must be returned")
	}
	other := &kubemootv1alpha1.Agent{ObjectMeta: metav1.ObjectMeta{Name: roleToolerResume, Namespace: testCrewNS}}
	if _, err := r.withOnboardingHint(context.Background(), other); err != nil {
		t.Errorf("only a coordinator reads the crew: %v", err)
	}
}

// An onboarding agent with no module at all says so in its status, and the condition clears when the module appears.
func TestMissingDefaultModuleIsACondition(t *testing.T) {
	t.Setenv("OPERATOR_NAMESPACE", testOpNS)
	scheme := runtime.NewScheme()
	if err := kubemootv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	agent := internalAgent(envOnboardingMode)
	cli := fake.NewClientBuilder().WithScheme(scheme).WithObjects(agent).WithStatusSubresource(agent).Build()
	r := &AgentReconciler{Client: cli, Scheme: scheme}
	ctx := context.Background()
	if err := r.syncDefaultModuleCondition(ctx, agent); err != nil {
		t.Fatal(err)
	}
	c := meta.FindStatusCondition(agent.Status.Conditions, ConditionDefaultModule)
	if c == nil || c.Status != metav1.ConditionFalse || c.Reason != "DefaultModuleMissing" {
		t.Fatalf("condition = %+v", c)
	}
	if err := cli.Create(ctx, module(testOpNS, moduleOnboarding, 30, defaultOnboard)); err != nil {
		t.Fatal(err)
	}
	if err := r.syncDefaultModuleCondition(ctx, agent); err != nil {
		t.Fatal(err)
	}
	if meta.FindStatusCondition(agent.Status.Conditions, ConditionDefaultModule) != nil {
		t.Error("the condition must clear once the default module exists")
	}
}

// Creating or editing a default module enqueues an onboarding-mode agent that lists no module, in any namespace,
// and not one with its own labelled module or one that is not in the mode.
func TestDefaultModuleChangeEnqueuesTheAgentsItServes(t *testing.T) {
	t.Setenv("OPERATOR_NAMESPACE", testOpNS)
	scheme := runtime.NewScheme()
	if err := kubemootv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	unlisted := internalAgent(envOnboardingMode)
	overridden := internalAgent(envOnboardingMode, "mine")
	overridden.Name = "overridden"
	ordinary := internalAgent("")
	ordinary.Name = "ordinary"
	cli := fake.NewClientBuilder().WithScheme(scheme).WithObjects(unlisted, overridden, ordinary,
		answering(module(testCrewNS, "mine", 30, "MINE"), kindOnboarding)).Build()
	reqs := mapPromptModuleToAgentRequests(context.Background(), cli, module(testOpNS, moduleOnboarding, 30, defaultOnboard))
	if len(reqs) != 1 || reqs[0].Name != "onboarder" || reqs[0].Namespace != testCrewNS {
		t.Errorf("requests = %v", reqs)
	}
	if reqs := mapPromptModuleToAgentRequests(context.Background(), cli, module(testOpNS, moduleRtfm, 30, defaultRtfm)); len(reqs) != 0 {
		t.Errorf("an RTFM default must not enqueue an onboarding agent: %v", reqs)
	}
}
