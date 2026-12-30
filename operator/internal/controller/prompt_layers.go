package controller

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/promptlayers"
)

// An agent's prompt is built from PromptModules in six layers, lowest first: base (modules
// labelled base in the operator's namespace), moot-archetype (the files of the MootArchetype of the
// agent's Moot, in the operator's namespace), moot (labelled moot in the agent's namespace),
// crew-archetype (the files of the CrewArchetype of the agent's Crew that name no role, then the
// files of the role the agent's discussRole names), crew (the agent's promptRefs, and the internal
// default modules) and agent (labelled agent, with kubemoot.ai/agent naming this agent). The same
// file name in a higher layer replaces the lower one. promptlayers.Merge does that; this file gathers the modules.
const (
	// labelLayer names the layer of a PromptModule: base, moot, crew or agent. Unset means crew.
	labelLayer = "kubemoot.ai/layer"

	// ConditionBasePromptFiles is the Agent condition that is False, with reason
	// BaseFileMissing, while a file the runtime reads is in no layer. The runtime then reports
	// the missing file as an error when it needs it; it never falls back to built-in text.
	ConditionBasePromptFiles = "BasePromptFiles"
	reasonBaseFileMissing    = "BaseFileMissing"

	// ConditionPromptOverrideRejected is the Agent condition that is False, with reason
	// ModuleRejected, while a PromptModule of one of its layers was left out of the merge: its
	// file or frontmatter cannot be read, or it replaces a base file and changes what the runtime
	// depends on in it. The other modules still merge. The webhook refuses the same modules; this is
	// the check that holds where the webhook is off or an object was written before it.
	ConditionPromptOverrideRejected = "PromptOverrideRejected"
	reasonModuleRejected            = "ModuleRejected"
)

// requiredBaseFiles are the prompt files the agent runtime reads by name. The operator chart
// ships each as a base-layer module (operator/chart/kubemoot-operator/prompts/kubemoot).
var requiredBaseFiles = []string{
	"advisory.md", "claims.md", "conversation-context.md", "discussion.md", "evaluation-triage.md",
	"memory.md", "peer-answer.md", "ratify.md", "ratify-revision.md", "reading.md", "recheck.md",
	"recheck-answered.md", "recheck-relay.md", "reengage.md", "second-brief.md", "signal-tool.md",
	"subcommittee-selection.md", "synthesis-files.md", "tool-less.md", "tool-result-limits.md",
	"tool-result-standin.md", "triage.md",
	"advisory.schema.json", "claims.schema.json", "reading.schema.json", "subcommittee-selection.schema.json",
	"triage.schema.json",
	"call-manifest.md", "context-blocks.md", "turn-context.md",
}

// systemBaseFiles are the base files the runtime does not read by name: system files that join every
// agent's system prompt, shipped in the same directory as the required ones. A missing one is no
// condition, since the runtime does not depend on it.
var systemBaseFiles = []string{"careful-worker.md"}

// assemblePolicyPrompts is every prompt key of the agent's policy ConfigMap: system.txt, each
// turn, tool and schema file, and layers.json. The ConfigMap and the pod hash both come from it.
func (r *AgentReconciler) assemblePolicyPrompts(ctx context.Context, agent *kubemootv1alpha1.Agent) (map[string]string, error) {
	res, err := r.mergePrompts(ctx, agent)
	return res.Data, err
}

// mergePrompts is the merge with the modules it left out.
func (r *AgentReconciler) mergePrompts(ctx context.Context, agent *kubemootv1alpha1.Agent) (promptlayers.Result, error) {
	modules, err := r.gatherLayerModules(ctx, agent)
	if err != nil {
		return promptlayers.Result{}, err
	}
	return promptlayers.Merge(modules)
}

// gatherLayerModules reads the modules of all six layers for an agent.
func (r *AgentReconciler) gatherLayerModules(ctx context.Context, agent *kubemootv1alpha1.Agent) ([]promptlayers.Module, error) {
	own, err := loadPromptModules(ctx, r.Client, agent.Namespace, agent.Spec.PromptRefs)
	if err != nil {
		return nil, err
	}
	internal, err := defaultInternalModules(ctx, r.Client, agent, own)
	if err != nil {
		return nil, err
	}
	var out []promptlayers.Module
	seen := map[string]bool{}
	add := func(pms []kubemootv1alpha1.PromptModule, isDefault bool) {
		for i := range pms {
			key := pms[i].Namespace + "/" + pms[i].Name
			if !seen[key] {
				seen[key] = true
				out = append(out, layerModule(&pms[i], isDefault))
			}
		}
	}
	add(own, false)
	add(internal.defaults, true)
	archetypes, err := r.archetypeLayerModules(ctx, agent)
	if err != nil {
		return nil, err
	}
	add(archetypes, false)
	for _, q := range []struct {
		ns     string
		labels client.MatchingLabels
	}{
		{operatorNamespace(), client.MatchingLabels{labelLayer: string(promptlayers.LayerBase)}},
		{agent.Namespace, client.MatchingLabels{labelLayer: string(promptlayers.LayerMoot)}},
		{agent.Namespace, client.MatchingLabels{labelLayer: string(promptlayers.LayerAgent), labelAgent: agent.Name}},
	} {
		list := &kubemootv1alpha1.PromptModuleList{}
		if err := r.List(ctx, list, client.InNamespace(q.ns), q.labels); err != nil {
			return nil, fmt.Errorf("listing %s PromptModules in %s: %w", q.labels[labelLayer], q.ns, err)
		}
		add(list.Items, false)
	}
	return out, nil
}

// layerModule is a PromptModule as the merge sees it. A module that answers an internal agent
// kind provides that kind's file, so it replaces the default of the same file.
func layerModule(pm *kubemootv1alpha1.PromptModule, isDefault bool) promptlayers.Module {
	file := pm.Spec.File
	layer := promptlayers.ParseLayer(pm.Labels[labelLayer])
	role := ""
	if layer == promptlayers.LayerCrewArchetype {
		role = pm.Labels[annoRole]
	}
	if kind := pm.Labels[labelAnswers]; file == "" && kind != "" {
		file = "answers-" + kind + ".md"
	}
	if kind, ok := defaultModuleKind(pm); ok && file == "" {
		file = "answers-" + kind.name + ".md"
	}
	return promptlayers.Module{
		Name: pm.Name, File: file, Use: pm.Spec.Use, Order: pm.Spec.Order, Default: isDefault,
		Layer: layer, Role: role, Content: pm.Spec.Content,
	}
}

// archetypeLayerModules reads the two archetype layers for an agent: the files of the MootArchetype of
// its Moot, and the files of the CrewArchetype of its Crew that name no role or the agent's own role.
func (r *AgentReconciler) archetypeLayerModules(ctx context.Context, agent *kubemootv1alpha1.Agent) ([]kubemootv1alpha1.PromptModule, error) {
	moot, err := r.mootOfNamespace(ctx, agent.Namespace)
	if err != nil {
		return nil, err
	}
	// An archetype that is not installed adds no files, whatever PromptModules carry its name: the
	// ArchetypeResolved condition says "no archetype files reach the agents", and this keeps it true.
	mootArch, mootChoice, err := mootArchetypeWith(ctx, r.Client, moot)
	if err != nil {
		return nil, err
	}
	crew, err := crewOfAgent(ctx, r.Client, agent)
	if err != nil {
		return nil, err
	}
	crewFiles, err := r.crewArchetypeFiles(ctx, crew, moot, agent.Spec.DiscussRole)
	if err != nil {
		return nil, err
	}
	if mootArch == nil {
		return crewFiles, nil
	}
	mootFiles, err := archetypeModules(ctx, r.Client, promptlayers.LayerMootArchetype, mootChoice.Name)
	return append(mootFiles, crewFiles...), err
}

// crewArchetypeFiles is the files of the crew's CrewArchetype that name no role or the given role; none when the
// archetype is not installed.
func (r *AgentReconciler) crewArchetypeFiles(ctx context.Context, crew *kubemootv1alpha1.Crew, moot *kubemootv1alpha1.Moot, role string) ([]kubemootv1alpha1.PromptModule, error) {
	arch, choice, err := crewArchetypeWith(ctx, r.Client, crew, moot)
	if err != nil || arch == nil {
		return nil, err
	}
	files, err := archetypeModules(ctx, r.Client, promptlayers.LayerCrewArchetype, choice.Name)
	if err != nil {
		return nil, err
	}
	out := make([]kubemootv1alpha1.PromptModule, 0, len(files))
	for i := range files {
		if own := files[i].Labels[annoRole]; own == "" || own == role {
			out = append(out, files[i])
		}
	}
	return out, nil
}

// promptHashOf is the hash of every prompt key, so a change to any file rolls the pod.
func promptHashOf(prompts map[string]string) string {
	keys := make([]string, 0, len(prompts))
	for k := range prompts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var sb strings.Builder
	for _, k := range keys {
		raw, _ := json.Marshal([2]string{k, prompts[k]})
		sb.Write(raw)
		sb.WriteByte('\n')
	}
	return hashString(sb.String())
}

// missingBaseFiles is the required files that no layer provides.
func missingBaseFiles(prompts map[string]string) []string {
	var sources map[string]promptlayers.Source
	_ = json.Unmarshal([]byte(prompts[promptlayers.LayersKey]), &sources)
	var missing []string
	for _, f := range requiredBaseFiles {
		if _, ok := sources[f]; !ok {
			missing = append(missing, f)
		}
	}
	return missing
}

// syncBasePromptCondition records BaseFileMissing when a file the runtime reads is in no layer,
// PromptOverrideRejected when the merge left a module out, and clears each when it no longer holds,
// writing the status when it changed.
func (r *AgentReconciler) syncBasePromptCondition(ctx context.Context, agent *kubemootv1alpha1.Agent) error {
	res, err := r.mergePrompts(ctx, agent)
	if err != nil {
		return r.setPromptLayersFailed(ctx, agent, err)
	}
	changed := setBaseFilesCondition(agent, missingBaseFiles(res.Data))
	if setRejectedCondition(agent, res.Rejected) {
		changed = true
	}
	if r.setArchetypeRoleCondition(ctx, agent) {
		changed = true
	}
	if len(res.Rejected) > 0 {
		logf.FromContext(ctx).Info("Prompt modules rejected", "agent", agent.Name, "modules", len(res.Rejected))
	}
	return r.writeConditionChange(ctx, agent, changed)
}

// setArchetypeRoleCondition records ArchetypeRole False, with reason ArchetypeRoleUnknown, while the
// agent's CrewArchetype does not declare its discussRole, and clears it when the role is declared, the
// agent has none or the archetype is not installed. It reports whether the condition changed.
func (r *AgentReconciler) setArchetypeRoleCondition(ctx context.Context, agent *kubemootv1alpha1.Agent) bool {
	archetype := r.crewArchetype(ctx, agent)
	role := agent.Spec.DiscussRole
	if archetype == nil || role == "" || archetypeDeclaresRole(archetype, role) {
		return meta.RemoveStatusCondition(&agent.Status.Conditions, ConditionArchetypeRole)
	}
	return meta.SetStatusCondition(&agent.Status.Conditions, metav1.Condition{
		Type: ConditionArchetypeRole, Status: metav1.ConditionFalse, Reason: reasonArchetypeRoleUnknown,
		ObservedGeneration: agent.Generation,
		Message: fmt.Sprintf("CrewArchetype %q declares no role %q, so the agent takes only the archetype's files that name no role",
			archetype.Name, role),
	})
}

// archetypeDeclaresRole reports whether the CrewArchetype lists the role.
func archetypeDeclaresRole(archetype *kubemootv1alpha1.CrewArchetype, role string) bool {
	for _, r := range archetype.Spec.Roles {
		if r.Name == role {
			return true
		}
	}
	return false
}

func setBaseFilesCondition(agent *kubemootv1alpha1.Agent, missing []string) bool {
	if len(missing) == 0 {
		return meta.RemoveStatusCondition(&agent.Status.Conditions, ConditionBasePromptFiles)
	}
	return meta.SetStatusCondition(&agent.Status.Conditions, metav1.Condition{
		Type: ConditionBasePromptFiles, Status: metav1.ConditionFalse, Reason: reasonBaseFileMissing,
		ObservedGeneration: agent.Generation,
		Message: fmt.Sprintf("the agent runtime reads these prompt files and no layer provides them: %s; the operator chart ships them as PromptModules labelled %s=base in namespace %s",
			strings.Join(missing, ", "), labelLayer, operatorNamespace()),
	})
}

func setRejectedCondition(agent *kubemootv1alpha1.Agent, rejected []promptlayers.Rejection) bool {
	if len(rejected) == 0 {
		return meta.RemoveStatusCondition(&agent.Status.Conditions, ConditionPromptOverrideRejected)
	}
	parts := make([]string, len(rejected))
	for i, r := range rejected {
		parts[i] = r.Module + ": " + r.Reason
	}
	return meta.SetStatusCondition(&agent.Status.Conditions, metav1.Condition{
		Type: ConditionPromptOverrideRejected, Status: metav1.ConditionFalse, Reason: reasonModuleRejected,
		ObservedGeneration: agent.Generation,
		Message:            "left out of the prompt layers, the rest merged: " + strings.Join(parts, "; "),
	})
}

// setPromptLayersFailed records that the layers could not be merged, and returns nil: the
// reconcile that builds the policy ConfigMap reports the same error.
func (r *AgentReconciler) setPromptLayersFailed(ctx context.Context, agent *kubemootv1alpha1.Agent, cause error) error {
	changed := meta.SetStatusCondition(&agent.Status.Conditions, metav1.Condition{
		Type: ConditionBasePromptFiles, Status: metav1.ConditionFalse, Reason: "PromptLayersInvalid",
		ObservedGeneration: agent.Generation, Message: cause.Error(),
	})
	return r.writeConditionChange(ctx, agent, changed)
}

func (r *AgentReconciler) writeConditionChange(ctx context.Context, agent *kubemootv1alpha1.Agent, changed bool) error {
	if !changed {
		return nil
	}
	if err := r.Status().Update(ctx, agent); err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("recording the %s condition in the status: %w", ConditionBasePromptFiles, err)
	}
	return nil
}
