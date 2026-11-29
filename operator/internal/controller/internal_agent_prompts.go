package controller

import (
	"context"
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// The onboarding agent and the documentation (RTFM) agent are Kubemoot's own. Each is told what
// it is for by a default PromptModule the chart ships in the operator's namespace. A crew
// replaces it with a PromptModule of its own labelled kubemoot.ai/answers with the kind's name.
const (
	envOnboardingMode  = "KUBEMOOT_ONBOARDING_MODE"
	envRtfmMode        = "KUBEMOOT_RTFM_MODE"
	annoOnboardingMode = "kubemoot.ai/onboarding-mode"
	annoRtfmMode       = "kubemoot.ai/rtfm-mode"

	// envOnboardingEnabled tells a coordinator its crew has an onboarding agent.
	envOnboardingEnabled = "KUBEMOOT_ONBOARDING_ENABLED"

	// labelAnswers names the kind of internal agent a PromptModule answers: onboarding or rtfm.
	labelAnswers = "kubemoot.ai/answers"

	kindOnboarding = "onboarding"
	kindRtfm       = "rtfm"

	moduleOnboarding = "kubemoot-onboarding"
	moduleRtfm       = "kubemoot-rtfm"

	// ConditionDefaultModule is the Agent condition that is False, with reason DefaultModuleMissing,
	// while an onboarding or RTFM agent has no module: Kubemoot's default is not in the operator's
	// namespace and the agent names none of its own.
	ConditionDefaultModule    = "DefaultPromptModule"
	reasonDefaultModuleAbsent = "DefaultModuleMissing"
)

// internalKind is one kind of Kubemoot's own agent: the name a module answers it by, and its default module.
type internalKind struct{ name, module string }

var (
	kindOnboardingAgent = internalKind{kindOnboarding, moduleOnboarding}
	kindRtfmAgent       = internalKind{kindRtfm, moduleRtfm}
)

// internalAgentKinds is the kinds of internal agent this agent is, from the mode switches an
// Agent declares: an environment variable in spec.deployment.env or an annotation.
func internalAgentKinds(agent *kubemootv1alpha1.Agent) []internalKind {
	var kinds []internalKind
	if modeOn(agent, envOnboardingMode, annoOnboardingMode) {
		kinds = append(kinds, kindOnboardingAgent)
	}
	if modeOn(agent, envRtfmMode, annoRtfmMode) {
		kinds = append(kinds, kindRtfmAgent)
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

func (k internalKind) in(kinds []internalKind) bool {
	for _, o := range kinds {
		if o == k {
			return true
		}
	}
	return false
}

// answersKind reports whether one of the modules is labelled as answering the kind: the crew's
// replacement of the default. A module that only mentions a marker does not count.
func answersKind(modules []kubemootv1alpha1.PromptModule, kind internalKind) bool {
	for _, m := range modules {
		if m.Labels[labelAnswers] == kind.name {
			return true
		}
	}
	return false
}

// internalModules is what an internal agent is given besides its own modules.
type internalModules struct {
	defaults []kubemootv1alpha1.PromptModule // Kubemoot's default module for each kind not replaced
	missing  []string                        // the default modules that are not in the operator's namespace
}

// defaultInternalModules finds Kubemoot's default module for each kind of internal agent the
// agent is, unless one of its own modules answers that kind. The default is read from the
// operator's namespace.
func defaultInternalModules(ctx context.Context, cli client.Client, agent *kubemootv1alpha1.Agent,
	own []kubemootv1alpha1.PromptModule) (internalModules, error) {
	var out internalModules
	for _, kind := range internalAgentKinds(agent) {
		if answersKind(own, kind) {
			continue
		}
		pm := &kubemootv1alpha1.PromptModule{}
		err := cli.Get(ctx, types.NamespacedName{Name: kind.module, Namespace: operatorNamespace()}, pm)
		if apierrors.IsNotFound(err) {
			out.missing = append(out.missing, kind.module)
			continue
		}
		if err != nil {
			return out, err
		}
		out.defaults = append(out.defaults, *pm)
	}
	return out, nil
}

// syncDefaultModuleCondition records DefaultModuleMissing on an internal agent that has no
// module, and clears it otherwise, writing the status when it changed.
func (r *AgentReconciler) syncDefaultModuleCondition(ctx context.Context, agent *kubemootv1alpha1.Agent) error {
	var missing []string
	if len(internalAgentKinds(agent)) > 0 {
		own, err := loadPromptModules(ctx, r.Client, agent.Namespace, agent.Spec.PromptRefs)
		if err != nil {
			return err
		}
		found, err := defaultInternalModules(ctx, r.Client, agent, own)
		if err != nil {
			return err
		}
		missing = found.missing
	}
	var changed bool
	if len(missing) == 0 {
		changed = meta.RemoveStatusCondition(&agent.Status.Conditions, ConditionDefaultModule)
	} else {
		msg := fmt.Sprintf("the agent is in onboarding or RTFM mode and no module tells it what it is for: %s is not in namespace %s and the agent's promptRefs hold no module labelled %s",
			strings.Join(missing, ", "), operatorNamespace(), labelAnswers)
		logf.FromContext(ctx).Info("Default prompt module missing", "agent", agent.Name, "modules", missing)
		changed = meta.SetStatusCondition(&agent.Status.Conditions, metav1.Condition{
			Type: ConditionDefaultModule, Status: metav1.ConditionFalse, Reason: reasonDefaultModuleAbsent,
			ObservedGeneration: agent.Generation, Message: msg,
		})
	}
	if !changed {
		return nil
	}
	if err := r.Status().Update(ctx, agent); err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("recording the DefaultPromptModule condition in the status: %w", err)
	}
	return nil
}

type onboardingHintKey struct{}

// withOnboardingHint reads, once per reconcile, whether the crew of a coordinator has an agent in
// onboarding mode (the crew is the namespace, so no chart switch decides it) and carries the
// answer in the context for the environment. A list error is returned, so the reconcile retries
// and the pod spec is not changed by a read that failed.
func (r *AgentReconciler) withOnboardingHint(ctx context.Context, agent *kubemootv1alpha1.Agent) (context.Context, error) {
	if agent.Spec.DiscussRole != roleCoordinator {
		return ctx, nil
	}
	list := &kubemootv1alpha1.AgentList{}
	if err := r.List(ctx, list, client.InNamespace(agent.Namespace)); err != nil {
		return ctx, fmt.Errorf("listing the crew's agents for the onboarding hint: %w", err)
	}
	for i := range list.Items {
		if kindOnboardingAgent.in(internalAgentKinds(&list.Items[i])) {
			return context.WithValue(ctx, onboardingHintKey{}, true), nil
		}
	}
	return ctx, nil
}

// onboardingEnabledEnvVars tells a coordinator its crew has an onboarding agent, as
// withOnboardingHint found.
func onboardingEnabledEnvVars(ctx context.Context) []corev1.EnvVar {
	if on, _ := ctx.Value(onboardingHintKey{}).(bool); !on {
		return nil
	}
	return []corev1.EnvVar{{Name: envOnboardingEnabled, Value: valueTrue}}
}

// onboardingAgentChanged selects the events of Agents in onboarding mode, so the coordinators of
// the namespace follow an onboarding agent that appears, goes, or changes mode.
func onboardingAgentChanged() predicate.Predicate {
	isOnboarding := func(o client.Object) bool {
		a, ok := o.(*kubemootv1alpha1.Agent)
		return ok && kindOnboardingAgent.in(internalAgentKinds(a))
	}
	return predicate.Funcs{
		CreateFunc: func(e event.CreateEvent) bool { return isOnboarding(e.Object) },
		DeleteFunc: func(e event.DeleteEvent) bool { return isOnboarding(e.Object) },
		UpdateFunc: func(e event.UpdateEvent) bool { return isOnboarding(e.ObjectOld) != isOnboarding(e.ObjectNew) },
	}
}

// defaultModuleKind is the kind a PromptModule is the default of: one of Kubemoot's default
// modules in the operator's namespace.
func defaultModuleKind(pm *kubemootv1alpha1.PromptModule) (internalKind, bool) {
	if pm.Namespace != operatorNamespace() {
		return internalKind{}, false
	}
	for _, k := range []internalKind{kindOnboardingAgent, kindRtfmAgent} {
		if pm.Name == k.module {
			return k, true
		}
	}
	return internalKind{}, false
}
