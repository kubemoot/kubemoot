package controller

import (
	"context"
	"os"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// The onboarding agent and the documentation (RTFM) agent are Kubemoot's own. Each is told what
// it is for by a default PromptModule the chart ships in the operator's namespace; a request
// reaches it under a marker line that the module speaks to.
const (
	envOnboardingMode  = "KUBEMOOT_ONBOARDING_MODE"
	envRtfmMode        = "KUBEMOOT_RTFM_MODE"
	annoOnboardingMode = "kubemoot.ai/onboarding-mode"
	annoRtfmMode       = "kubemoot.ai/rtfm-mode"

	// envOnboardingEnabled is set on the operator by the chart when internalAgents.onboardingAgent
	// is enabled; the operator passes it to every coordinator it renders, so the coordinator
	// offers the reply-onboard hint only where an onboarding agent exists.
	envOnboardingEnabled = "KUBEMOOT_ONBOARDING_ENABLED"

	moduleOnboarding = "kubemoot-onboarding"
	markerOnboarding = "[TOOL GAP]"
	moduleRtfm       = "kubemoot-rtfm"
	markerRtfm       = "[INDEX DOCS]"
)

// internalKind is one kind of Kubemoot's own agent: its default module and the marker an
// answering module speaks to.
type internalKind struct{ module, marker string }

// internalAgentKinds is the kinds of internal agent this agent is, from the mode switches an
// Agent declares today: an environment variable in spec.deployment.env or an annotation.
func internalAgentKinds(agent *kubemootv1alpha1.Agent) []internalKind {
	var kinds []internalKind
	if modeOn(agent, envOnboardingMode, annoOnboardingMode) {
		kinds = append(kinds, internalKind{moduleOnboarding, markerOnboarding})
	}
	if modeOn(agent, envRtfmMode, annoRtfmMode) {
		kinds = append(kinds, internalKind{moduleRtfm, markerRtfm})
	}
	return kinds
}

func modeOn(agent *kubemootv1alpha1.Agent, envName, annotation string) bool {
	if strings.EqualFold(agent.Annotations[annotation], valueTrue) {
		return true
	}
	if agent.Spec.Deployment == nil {
		return false
	}
	for _, e := range agent.Spec.Deployment.Env {
		if e.Name == envName && strings.EqualFold(e.Value, valueTrue) {
			return true
		}
	}
	return false
}

// defaultInternalModules returns Kubemoot's default module for each kind of internal agent the
// agent is, unless one of its own modules already speaks to that kind's marker (the crew's
// override). The default is read from the operator's namespace; one the chart did not ship
// (the internal agent is disabled there) adds nothing.
func (r *AgentReconciler) defaultInternalModules(ctx context.Context, agent *kubemootv1alpha1.Agent,
	own []kubemootv1alpha1.PromptModule) ([]kubemootv1alpha1.PromptModule, error) {
	var out []kubemootv1alpha1.PromptModule
	for _, kind := range internalAgentKinds(agent) {
		if answersMarker(own, kind.marker) {
			continue
		}
		pm := &kubemootv1alpha1.PromptModule{}
		err := r.Get(ctx, types.NamespacedName{Name: kind.module, Namespace: operatorNamespace()}, pm)
		if apierrors.IsNotFound(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, *pm)
	}
	return out, nil
}

func answersMarker(modules []kubemootv1alpha1.PromptModule, marker string) bool {
	for _, m := range modules {
		if strings.Contains(m.Spec.Content, marker) {
			return true
		}
	}
	return false
}

// onboardingEnabledEnvVars tells a coordinator its crew has an onboarding agent, when the chart
// enabled it on the operator.
func onboardingEnabledEnvVars() []corev1.EnvVar {
	if !strings.EqualFold(os.Getenv(envOnboardingEnabled), valueTrue) {
		return nil
	}
	return []corev1.EnvVar{{Name: envOnboardingEnabled, Value: valueTrue}}
}
