/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

// Package controller implements the Agent reconciler.
//
// Per kubemoot/docs/scheduler.md, Agents declare what they can do via
// spec.capabilities and PromptModule references. Models declare what they
// are via labels. An optional CrewSchedulingPolicy expresses require/prefer
// rules with Kubernetes-style label selectors.
//
// This reconciler walks the lifecycle for each Agent CR:
//
//  1. Resolve the CrewSchedulingPolicy for the agent's crew (if any).
//  2. For each phase (mulling, triage), filter Models against the policy's
//     require rules and Model.vramMib vs ModelServer capacity. Score the
//     feasible set against the prefer rules and pick the highest.
//  3. Build a policy ConfigMap (system.txt assembled from PromptModule refs)
//     and a Deployment with KUBEMOOT_* env vars pointing at the chosen
//     (model, server, endpoint).
//  4. Update Agent.status with readiness, scheduling decision, and
//     observed dependencies.
package controller

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	kubemootnats "github.com/kubemoot/kubemoot/operator/internal/nats"
	"github.com/kubemoot/kubemoot/operator/internal/retention"
	"github.com/kubemoot/kubemoot/operator/pkg/claims"
	"github.com/kubemoot/kubemoot/operator/pkg/crewscope"
	"github.com/kubemoot/kubemoot/operator/pkg/fitnessscript"
	meshcontract "github.com/kubemoot/kubemoot/operator/pkg/mesh"
	"github.com/kubemoot/kubemoot/operator/pkg/mootstore"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	nodev1 "k8s.io/api/node/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
)

// AgentReconciler reconciles Agent objects.
type AgentReconciler struct {
	// Recorder puts a Warning on the owner when a RAGSource of the name its generated one uses was not made
	// by the operator. Nil emits none.
	Recorder events.EventRecorder
	client.Client
	Scheme      *runtime.Scheme
	ConfigCache *ConfigCache
	// ToolAuthz is the tool gateway seam; when it is on, an agent of a namespace with a gateway
	// is given the token it presents on every tool call. Nil turns it off.
	ToolAuthz *ToolAuthz
	// NATSPublisher publishes crew resumes to NATS KV for embedding-based triage
	// selection (resume_sync.go). Nil in tests / when NATS is unconfigured — the
	// resume sync is a no-op and the agent-runtime degrades to keyword selection.
	NATS *kubemootnats.Pool
	// NetPol applies the egress policy generated for an Agent that declares egress.
	// Nil generates none.
	NetPol *NetPolicySync
	// MemoryStore is the Moot store. An agent of the Moot's namespace is given its address and a token
	// to call it with, which is how a crew keeps memory. Nil, or a store that serves another namespace,
	// gives the agent nothing, and the agent keeps no memory.
	MemoryStore StoreOf[StoreEndpoint]
}

// Phase names — the consent-3 archetype's phases. CrewSchedulingPolicy
// rule.phase strings are matched against these.
const (
	phaseMulling = "mulling"
	phaseTriage  = "triage"
)

// requeueUnscheduledInterval is how often the reconciler retries when no
// feasible Model exists yet — typically resolved when a ModelServer
// becomes Ready or a Model CR is created.
const requeueUnscheduledInterval = 30 * time.Second

// scoreCandidate computes the score and human-readable reason tokens for a
// (model, server) candidate under a given phase rule. It composes the
// policy-driven terms (policyScore) and the server's phase-aware scheduling weight. Both
// come from the spec, never from live server state (loaded models, agent
// counts): the pick becomes the agent's default endpoint in the pod template,
// and a pick that follows live state rolls the pod whenever the state moves.
// Where each inference call actually runs is decided per call by the runtime.
func scoreCandidate(phase string, rule *kubemootv1alpha1.SchedulingRule, m *kubemootv1alpha1.Model, prov *kubemootv1alpha1.ModelServer, sc phaseScoring) (int64, []string) {
	score, reasonParts := policyScore(rule, m, sc)

	if ps := serverScore(phase, prov); ps != 0 {
		score += ps
		reasonParts = append(reasonParts, fmt.Sprintf("server%+d", ps))
	}
	return score, reasonParts
}

// preferRuleScore sums the weights of every Prefer term in rule that matches the
// Model's labels (its selector and every expression), returning the total and a
// reason fragment per match. A nil rule, an empty term, or a term that does not
// parse contributes nothing.
func preferRuleScore(rule *kubemootv1alpha1.SchedulingRule, m *kubemootv1alpha1.Model) (int64, []string) {
	if rule == nil {
		return 0, nil
	}
	var score int64
	var reasonParts []string
	for _, pref := range rule.Prefer {
		if pref.Selector == nil && len(pref.Expressions) == 0 {
			continue
		}
		if termMatches(pref, m.Labels) {
			score += int64(pref.Weight)
			reasonParts = append(reasonParts, fmt.Sprintf("prefer+%d", pref.Weight))
		}
	}
	return score, reasonParts
}

// isCoordinator reports whether an agent is its crew's coordinator: declared
// with discussRole coordinator, or with the kubemoot.ai/role=coordinator label
// that crews created before discussRole existed still carry. Every controller
// that needs the coordinator uses this one rule.
func isCoordinator(agent *kubemootv1alpha1.Agent) bool {
	return agent.Spec.DiscussRole == roleCoordinator || agent.Labels[annoRole] == roleCoordinator
}

// serverScore returns the phase-aware contribution from a ModelServer's
// scheduling weight. Mulling adds the weight (favoring heavy servers like
// a 5090 with weight=100); triage subtracts it (favoring lighter servers
// like a 4090 with weight=25). Without this term, servers carrying
// identically-labeled Models tie on the prefer rules and the alphabetical
// Model-name tiebreaker collapses every binding onto a single server.
func serverScore(phase string, prov *kubemootv1alpha1.ModelServer) int64 {
	if prov == nil || prov.Spec.Scheduling == nil {
		return 0
	}
	w := int64(prov.Spec.Scheduling.Weight)
	switch phase {
	case phaseMulling:
		return w
	case phaseTriage:
		return -w
	default:
		return 0
	}
}

const (
	defaultAgentRuntimeImage = "ghcr.io/kubemoot/agent-runtime:latest"
	defaultNATSURL           = "nats://nats.nats.svc.cluster.local:4222"
)

// +kubebuilder:rbac:groups=kubemoot.ai,resources=agents,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=kubemoot.ai,resources=agents/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=kubemoot.ai,resources=agents/finalizers,verbs=update
// +kubebuilder:rbac:groups=kubemoot.ai,resources=models,verbs=get;list;watch
// +kubebuilder:rbac:groups=kubemoot.ai,resources=modelservers,verbs=get;list;watch
// +kubebuilder:rbac:groups=kubemoot.ai,resources=crewschedulingpolicies,verbs=get;list;watch
// +kubebuilder:rbac:groups=kubemoot.ai,resources=mootarchetypes,verbs=get;list;watch
// +kubebuilder:rbac:groups=kubemoot.ai,resources=promptmodules,verbs=get;list;watch
// +kubebuilder:rbac:groups=kubemoot.ai,resources=ragsources,verbs=get;list;watch
// +kubebuilder:rbac:groups=kubemoot.ai,resources=mcpgateways,verbs=get;list;watch
// +kubebuilder:rbac:groups=apps,resources=deployments,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=core,resources=services,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=core,resources=configmaps,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=node.k8s.io,resources=runtimeclasses,verbs=get;list;watch

// reconcileBeforeWorkload does what an Agent gets before any workload is built, and reports whether that was
// all: a template gets its condition and nothing else, and an Agent that carried a removed memory type is
// rewritten and looked at again.
func (r *AgentReconciler) reconcileBeforeWorkload(ctx context.Context, agent *kubemootv1alpha1.Agent) (bool, error) {
	if isTemplate(agent) {
		return true, r.reconcileTemplate(ctx, agent)
	}
	return r.retireRemovedMemoryType(ctx, agent)
}

func (r *AgentReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	agent := &kubemootv1alpha1.Agent{}
	if err := r.Get(ctx, req.NamespacedName, agent); err != nil {
		if apierrors.IsNotFound(err) {
			return ctrl.Result{}, nil
		}
		return ctrl.Result{}, err
	}

	// A template is dormant: the one thing done for it is its condition. Nothing below this line
	// builds a workload, so a template never runs.
	if handled, err := r.reconcileBeforeWorkload(ctx, agent); err != nil || handled {
		return ctrl.Result{}, err
	}

	started := time.Now()
	log.V(1).Info("Reconciling Agent", "generation", agent.Generation, "runtimeClass", r.agentRuntimeClassName(agent))
	defer func() {
		log.V(1).Info("Reconciled Agent", "duration", time.Since(started).Round(time.Millisecond).String())
	}()

	// Resolve the workspace access once; the env, the contract and the status all read this answer.
	ctx = r.withWorkspace(ctx, agent)
	ctx, err := r.withOnboardingHint(ctx, agent)
	if err != nil {
		return ctrl.Result{}, err
	}

	if err := r.syncAgentConditions(ctx, agent); err != nil {
		return ctrl.Result{}, err
	}

	picks := r.resolvePicks(ctx, agent)
	if picks.cannotBuild(agent) {
		return r.markUnschedulable(ctx, agent, picks.waitErr)
	}

	policyCMName := agent.Name + "-policy"
	if stop, err := r.ensureAgentConfig(ctx, agent, picks.mulling, picks.triage, policyCMName); stop {
		return ctrl.Result{}, err
	}

	// Publish the crew's agent resumes for embedding-based triage selection
	// (coordinator only; hash-gated). Non-fatal — the agent-runtime degrades to
	// keyword self-selection if resumes/search are unavailable. See resume_sync.go.
	r.syncCrewResumes(ctx, agent)

	if err := r.ensureDeployment(ctx, agent, picks.mulling, picks.triage, policyCMName); err != nil {
		log.Error(err, "Failed to ensure Deployment")
		return ctrl.Result{}, err
	}
	return r.finishReconcile(ctx, agent, picks)
}

// syncAgentConditions records the conditions that do not depend on a model choice.
func (r *AgentReconciler) syncAgentConditions(ctx context.Context, agent *kubemootv1alpha1.Agent) error {
	if err := r.syncRuntimeClassCondition(ctx, agent); err != nil {
		return err
	}
	if err := r.syncReplicasLimitedCondition(ctx, agent); err != nil {
		return err
	}
	if err := r.syncToolsResolved(ctx, agent); err != nil {
		return err
	}
	if err := r.syncWorkspaceAccess(ctx, agent); err != nil {
		return err
	}
	return r.syncDefaultModuleCondition(ctx, agent)
}

// phasePicks is the model choice a reconcile builds with. While no model is feasible the
// picks are the last ones the live workload ran with (nil when it never ran with one), so
// the rest of the Agent still rolls out and only the model values wait.
type phasePicks struct {
	mulling, triage *modelPick
	// waiting is true when no model is feasible now; waitErr says why.
	waiting bool
	waitErr error
}

// resolvePicks picks the models, or holds the last ones when none is feasible.
func (r *AgentReconciler) resolvePicks(ctx context.Context, agent *kubemootv1alpha1.Agent) phasePicks {
	mulling, triage, err := r.pickPhaseModels(ctx, agent)
	if mulling != nil {
		return phasePicks{mulling: mulling, triage: triage}
	}
	held, heldTriage := r.heldPicks(ctx, agent)
	return phasePicks{mulling: held, triage: heldTriage, waiting: true, waitErr: err}
}

// cannotBuild reports whether the Agent's workload cannot be built yet. A sidecar-mode
// Agent's contract must name at least one model, so it waits for its first; a legacy
// runtime starts without model values.
func (p phasePicks) cannotBuild(agent *kubemootv1alpha1.Agent) bool {
	return p.mulling == nil && usesSidecar(agent)
}

// finishReconcile applies the Service and the network policies, then records the Agent's
// status: Running, or Unschedulable while no model is feasible.
func (r *AgentReconciler) finishReconcile(ctx context.Context, agent *kubemootv1alpha1.Agent, picks phasePicks) (ctrl.Result, error) {
	log := logf.FromContext(ctx)
	if err := r.ensureService(ctx, agent); err != nil {
		log.Error(err, "Failed to ensure Service")
		return ctrl.Result{}, err
	}
	if err := r.reconcileNetworkPolicies(ctx, agent, picks.mulling, picks.triage); err != nil {
		log.Error(err, "Failed to reconcile network policies")
		return ctrl.Result{}, err
	}
	if picks.waiting {
		return r.markUnschedulable(ctx, agent, picks.waitErr)
	}
	if err := r.refreshStatus(ctx, agent, picks.mulling, picks.triage); err != nil && !apierrors.IsNotFound(err) {
		log.Error(err, "Failed to refresh Agent status")
	}
	return ctrl.Result{}, nil
}

// pickPhaseModels picks the mulling and triage models for an agent. An
// unschedulable triage phase falls back to the mulling pick. A nil mulling pick
// comes with the error that explains it.
func (r *AgentReconciler) pickPhaseModels(ctx context.Context, agent *kubemootv1alpha1.Agent) (mulling, triage *modelPick, mullingErr error) {
	mulling, mullingErr = r.pickModel(ctx, agent, phaseMulling)
	triage, triageErr := r.pickModel(ctx, agent, phaseTriage)
	if triageErr != nil && mulling != nil {
		logf.FromContext(ctx).V(1).Info("Triage phase unschedulable; falling back to mulling pick", "reason", triageErr.Error())
		triage = mulling
	}
	return mulling, triage, mullingErr
}

// markUnschedulable sets the Agent's status to Unschedulable (using mullingErr's
// message when present) and requeues for a later retry once a feasible Model or
// Ready ModelServer appears.
func (r *AgentReconciler) markUnschedulable(ctx context.Context, agent *kubemootv1alpha1.Agent, mullingErr error) (ctrl.Result, error) {
	log := logf.FromContext(ctx)
	agent.Status.Phase = "Unschedulable"
	agent.Status.Ready = false
	syncModelDegraded(agent, nil, nil) // nothing runs, so nothing runs degraded
	if mullingErr != nil {
		agent.Status.Message = mullingErr.Error()
	} else {
		agent.Status.Message = "no feasible Model for mulling phase"
	}
	if err := r.Status().Update(ctx, agent); err != nil && !apierrors.IsNotFound(err) {
		log.Error(err, "Failed to update Agent status to Unschedulable")
	}
	return ctrl.Result{RequeueAfter: requeueUnscheduledInterval}, nil
}

// modelPick records the resolved (Model, ModelServer) for one phase.
type modelPick struct {
	// EngineType is the engine type of a held pick's server, read back from the Deployment.
	EngineType string
	// Unmet is the capabilities the phase's rule requires that the model lacks: the pick
	// runs degraded. Empty when the rule is met.
	Unmet    []string
	ModelID  string
	Endpoint string
	Reason   string
	Model    *kubemootv1alpha1.Model
	Server   *kubemootv1alpha1.ModelServer
	// Candidates is the phase's ranked candidate list (ModelID first), handed to
	// the runtime so its per-call pick can use a warm in-tolerance model.
	Candidates []modelCandidate
	// PreferFaster is the rule's preferFaster, handed to the runtime, which applies
	// it against live measured speeds. 0 is off.
	PreferFaster int32
}

// scheduleCandidate is one feasible (Model, ModelServer) pairing under
// consideration during pickModel scoring.
type scheduleCandidate struct {
	model  *kubemootv1alpha1.Model
	server *kubemootv1alpha1.ModelServer
	score  int64
	// policy is the policy-driven part of score (prefer weights, model size,
	// abilities), without the server's weight.
	policy int64
	reason string
	// unmet is the required capabilities the model lacks; empty when the rule is met.
	unmet []string
}

// candidateBefore orders feasible candidates: the higher score first; on a tie the
// Model with the smaller declared VRAM footprint (faster, and it leaves the GPU more
// room), a Model that declares none after those that do; then the Model name, so
// the order is deterministic. Without the footprint step a tie was settled by name,
// so whether a tooler landed on the small or the large Model depended on how the
// Models happened to be spelled.
func candidateBefore(a, b scheduleCandidate) bool {
	if a.score != b.score {
		return a.score > b.score
	}
	av, bv := a.model.Spec.AcceleratorMemory(), b.model.Spec.AcceleratorMemory()
	if av != bv {
		if av == 0 || bv == 0 {
			return bv == 0
		}
		return av < bv
	}
	return a.model.Name < b.model.Name
}

// catalogBefore orders candidates from the cluster catalog: the model the policy
// ranks higher first, whatever server carries it; the server's scheduling weight
// only decides among the same policy score. A server's weight says which server to
// prefer for a model, not how good a model is, and servers a cluster owner sets
// weights on (a CPU server at 50 beside accelerator servers with none) are not
// comparable with the policy's points, so adding the two let a weight outrank a model
// the policy ranked far higher. Ties continue as in candidateBefore.
func catalogBefore(a, b scheduleCandidate) bool {
	if a.policy != b.policy {
		return a.policy > b.policy
	}
	return candidateBefore(a, b)
}

// pickModel runs filter+score for one phase and returns the best feasible pick.
// The ranking reads only spec-level inputs (see scoreCandidate), so the same
// Models and servers always yield the same pick and the agent's pod template
// stays put while models load and unload.
func (r *AgentReconciler) pickModel(ctx context.Context, agent *kubemootv1alpha1.Agent, phase string) (*modelPick, error) {
	policy, rule := r.findPolicyAndRule(ctx, agent, phase)

	src, err := r.modelSource(ctx, agent.Namespace)
	if err != nil {
		return nil, err
	}
	models := &kubemootv1alpha1.ModelList{Items: src.Models}

	sc := newPhaseScoring(agent, policy, rule, src.Mode)
	feasible, rule, err := r.feasibleOrDegraded(ctx, agent, phase, rule, models, sc)
	if err != nil {
		return nil, err
	}

	if len(feasible) == 0 {
		return nil, errors.New(noMatchReason(phase, rule, src, agent.Namespace))
	}

	before := candidateBefore
	if src.Mode == catalogModeCluster {
		before = catalogBefore
	}
	sort.SliceStable(feasible, func(i, j int) bool { return candidateRanksBefore(feasible[i], feasible[j], before) })
	pick := feasible[0]

	reason := pick.reason
	if reason == "" {
		reason = fmt.Sprintf("first feasible Model for phase=%s", phase)
	}
	if len(pick.unmet) > 0 {
		reason = fmt.Sprintf("no model has %s; best available (%s)", strings.Join(pick.unmet, ", "), reason)
	}
	return &modelPick{
		Unmet:        pick.unmet,
		ModelID:      pick.model.Spec.Model,
		Endpoint:     pick.server.EndpointFor(pick.model.Spec.Model),
		Reason:       reason,
		Model:        pick.model,
		Server:       pick.server,
		Candidates:   rankedCandidates(pick.model.Spec.Model, rule, models.Items, sc),
		PreferFaster: preferFasterOf(rule),
	}, nil
}

// feasibleOrDegraded is the feasible candidates under the rule as it stands. When there are
// none and the rule has hard constraints, it is the feasible candidates with those
// constraints waived, and the returned rule is the relaxed one: the phase does not fail
// while any model can run, it runs on the model that meets the most of what was asked.
func (r *AgentReconciler) feasibleOrDegraded(ctx context.Context, agent *kubemootv1alpha1.Agent, phase string, rule *kubemootv1alpha1.SchedulingRule, models *kubemootv1alpha1.ModelList, sc phaseScoring) ([]scheduleCandidate, *kubemootv1alpha1.SchedulingRule, error) {
	feasible, err := r.feasibleCandidates(ctx, agent, phase, rule, models, sc)
	if err != nil || len(feasible) > 0 || !degradable(rule) {
		return feasible, rule, err
	}
	relaxed := relaxedRule(rule)
	feasible, err = r.feasibleCandidates(ctx, agent, phase, relaxed, models, sc)
	return feasible, relaxed, err
}

// candidateRanksBefore orders two feasible candidates: fewer unmet capabilities first, then
// the ranking of the Models' source.
func candidateRanksBefore(a, b scheduleCandidate, before func(a, b scheduleCandidate) bool) bool {
	if fewer, decided := fewerUnmet(a.unmet, b.unmet); decided {
		return fewer
	}
	return before(a, b)
}

// feasibleCandidates filters the Models against the phase's require selector and
// VRAM capacity, resolves each Model's server, and scores the survivors. It
// returns the scored candidate set (unsorted) for pickModel to rank. effBias
// comes from newPhaseScoring.
func (r *AgentReconciler) feasibleCandidates(ctx context.Context, agent *kubemootv1alpha1.Agent, phase string, rule *kubemootv1alpha1.SchedulingRule, models *kubemootv1alpha1.ModelList, sc phaseScoring) ([]scheduleCandidate, error) {
	var feasible []scheduleCandidate
	for i := range models.Items {
		m := &models.Items[i]
		cand, ok, err := r.evaluateCandidate(ctx, agent, phase, rule, m, sc)
		if err != nil {
			return nil, err
		}
		if ok {
			feasible = append(feasible, cand)
		}
	}
	return feasible, nil
}

// evaluateCandidate decides whether a single Model is feasible for the phase and,
// if so, returns its scored candidate. ok=false means the Model was filtered out
// (not ready, require-mismatch, no ready server, or VRAM-too-large). A non-nil
// error is only an invalid require selector (which aborts the whole pick).
func (r *AgentReconciler) evaluateCandidate(ctx context.Context, agent *kubemootv1alpha1.Agent, phase string, rule *kubemootv1alpha1.SchedulingRule, m *kubemootv1alpha1.Model, sc phaseScoring) (scheduleCandidate, bool, error) {
	prov, feasible, err := r.candidateFeasible(ctx, agent, phase, rule, m)
	if err != nil || !feasible {
		return scheduleCandidate{}, false, err
	}
	score, reasonParts := scoreCandidate(phase, rule, m, prov, sc)
	policy := score - serverScore(phase, prov)
	return scheduleCandidate{
		model:  m,
		server: prov,
		score:  score,
		policy: policy,
		reason: strings.Join(reasonParts, ","),
		unmet:  unmetCapabilities(sc.Required, m.Labels),
	}, true, nil
}

// candidateFeasible applies the feasibility gates for one (Model, phase): the
// Model must be Ready, satisfy the rule's Require constraints, resolve to a Ready
// ModelServer, and fit the server's VRAM. Returns the resolved server with
// feasible=true only when every gate passes; a malformed Require selector is the
// one error (it can't be silently skipped without masking a misconfiguration).
func (r *AgentReconciler) candidateFeasible(ctx context.Context, agent *kubemootv1alpha1.Agent, phase string, rule *kubemootv1alpha1.SchedulingRule, m *kubemootv1alpha1.Model) (*kubemootv1alpha1.ModelServer, bool, error) {
	if !m.Status.Ready {
		return nil, false, nil
	}
	matches, err := requireMatches(rule, m.Labels)
	if err != nil {
		return nil, false, fmt.Errorf("invalid require for phase %s: %w", phase, err)
	}
	if !matches {
		return nil, false, nil
	}
	prov, ok := r.serverOf(ctx, agent.Namespace, m)
	if !ok || !prov.Status.Ready {
		return nil, false, nil
	}
	if !modelFitsServer(m, prov) {
		return nil, false, nil
	}
	return prov, true, nil
}

// modelFitsServer reports whether the Model's declared VRAM fits the server's
// total VRAM. Unknown VRAM on either side (0) is treated as a fit (not enough
// information to exclude).
func modelFitsServer(m *kubemootv1alpha1.Model, prov *kubemootv1alpha1.ModelServer) bool {
	if need, total := m.Spec.AcceleratorMemory(), prov.Status.Capacity.TotalMiB(); need > 0 && total > 0 {
		return int64(need) <= total
	}
	return true
}

// resolveServer looks up a ModelServer in the agent's namespace then
// cluster-wide. Returns (server, true) on success or (nil, false) if absent.
func (r *AgentReconciler) resolveServer(ctx context.Context, namespace, name string) (*kubemootv1alpha1.ModelServer, bool) {
	prov := &kubemootv1alpha1.ModelServer{}
	// Try agent's namespace first.
	if err := r.Get(ctx, types.NamespacedName{Name: name, Namespace: namespace}, prov); err == nil {
		return prov, true
	}
	// Then try the operator's namespace.
	if err := r.Get(ctx, types.NamespacedName{Name: name, Namespace: operatorNamespace()}, prov); err == nil {
		return prov, true
	}
	// Last try: cluster-scoped lookup with empty namespace.
	if err := r.Get(ctx, types.NamespacedName{Name: name}, prov); err == nil {
		return prov, true
	}
	return nil, false
}

// findPolicyAndRule returns the CrewSchedulingPolicy and the rule within it
// matching the phase for this agent's crew. Returns (nil, nil) if no policy
// applies or no rule for the phase. The policy is returned alongside the
// rule so callers can read policy-scoped fields (e.g. QualityBias) without
// re-listing the policy.
func (r *AgentReconciler) findPolicyAndRule(ctx context.Context, agent *kubemootv1alpha1.Agent, phase string) (*kubemootv1alpha1.CrewSchedulingPolicy, *kubemootv1alpha1.SchedulingRule) {
	for _, p := range r.matchingPolicies(ctx, agent) {
		for j := range p.Spec.Rules {
			rule := &p.Spec.Rules[j]
			if rule.Phase == phase {
				return p, rule
			}
		}
	}
	return nil, nil
}

// matchingPolicies returns the CrewSchedulingPolicies that govern the agent's
// crew, ordered by name. When several match, the first by name wins for each
// field it sets (a phase rule, a placement policy). A list error is logged and
// yields none; reads come from the informer cache, so this is rare.
func (r *AgentReconciler) matchingPolicies(ctx context.Context, agent *kubemootv1alpha1.Agent) []*kubemootv1alpha1.CrewSchedulingPolicy {
	policies := &kubemootv1alpha1.CrewSchedulingPolicyList{}
	if err := r.List(ctx, policies, client.InNamespace(agent.Namespace)); err != nil {
		logf.FromContext(ctx).Error(err, "Listing CrewSchedulingPolicies failed", "agent", agent.Name)
		return nil
	}
	crew := agent.Labels[labelCrew]
	var out []*kubemootv1alpha1.CrewSchedulingPolicy
	for i := range policies.Items {
		if policyAppliesTo(&policies.Items[i], crew) {
			out = append(out, &policies.Items[i])
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// ensurePolicyConfigMap assembles system.txt from PromptModule refs and
// writes a ConfigMap mounted at /etc/kubemoot/policy.
func (r *AgentReconciler) ensurePolicyConfigMap(ctx context.Context, agent *kubemootv1alpha1.Agent, mulling, triage *modelPick, cmName string) error {
	systemTxt, err := r.assembleSystemPrompt(ctx, agent)
	if err != nil {
		return err
	}
	data := map[string]string{keySystemTxt: systemTxt}
	if binding := modelBindingData(mulling, triage); binding != "" {
		data[keyModelBinding] = binding
	}
	desired := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      cmName,
			Namespace: agent.Namespace,
			Labels: map[string]string{
				labelManagedBy: managedByValue,
				labelAgent:     agent.Name,
			},
		},
		Data: data,
	}
	if err := controllerutil.SetControllerReference(agent, desired, r.Scheme); err != nil {
		return fmt.Errorf("setting owner ref on ConfigMap: %w", err)
	}
	existing := &corev1.ConfigMap{}
	err = r.Get(ctx, types.NamespacedName{Name: cmName, Namespace: agent.Namespace}, existing)
	if apierrors.IsNotFound(err) {
		return r.Create(ctx, desired)
	}
	if err != nil {
		return err
	}
	if reflect.DeepEqual(existing.Data, data) {
		return nil
	}
	existing.Data = data
	return r.Update(ctx, existing)
}

// assembleSystemPrompt resolves PromptModule references, adds Kubemoot's default module for an
// onboarding or documentation agent that has no module of its own for the kind, sorts by Order,
// and concatenates their content into a single system prompt string.
func (r *AgentReconciler) assembleSystemPrompt(ctx context.Context, agent *kubemootv1alpha1.Agent) (string, error) {
	modules, err := loadPromptModules(ctx, r.Client, agent.Namespace, agent.Spec.PromptRefs)
	if err != nil {
		return "", err
	}
	internal, err := defaultInternalModules(ctx, r.Client, agent, modules)
	if err != nil {
		return "", err
	}
	return joinPromptModules(append(modules, internal.defaults...)), nil
}

// loadPromptModules resolves the named PromptModules in a namespace. A module that does not
// exist is skipped.
func loadPromptModules(ctx context.Context, cli client.Client, namespace string, refs []string) ([]kubemootv1alpha1.PromptModule, error) {
	var modules []kubemootv1alpha1.PromptModule
	for _, ref := range refs {
		pm := &kubemootv1alpha1.PromptModule{}
		if err := cli.Get(ctx, types.NamespacedName{Name: ref, Namespace: namespace}, pm); err != nil {
			if apierrors.IsNotFound(err) {
				continue
			}
			return nil, err
		}
		modules = append(modules, *pm)
	}
	return modules, nil
}

// joinPromptModules concatenates the modules' content by Order, then by name.
func joinPromptModules(modules []kubemootv1alpha1.PromptModule) string {
	sort.SliceStable(modules, func(i, j int) bool {
		if modules[i].Spec.Order != modules[j].Spec.Order {
			return modules[i].Spec.Order < modules[j].Spec.Order
		}
		return modules[i].Name < modules[j].Name
	})
	var sb strings.Builder
	for i, m := range modules {
		if i > 0 {
			sb.WriteString("\n\n")
		}
		sb.WriteString(m.Spec.Content)
	}
	return sb.String()
}

// ensureDeployment creates or updates the agent's Deployment.
func (r *AgentReconciler) ensureDeployment(ctx context.Context, agent *kubemootv1alpha1.Agent, mulling, triage *modelPick, policyCMName string) error {
	if _, held := runtimeClassHold(agent.Status.Conditions); held {
		// The RuntimeClass the pods ask for does not exist; an existing Deployment is left as it is.
		return nil
	}
	// Assemble the system prompt so its hash can ride in the pod template; a
	// PromptModule edit then changes the hash -> rolls the pod (agents cache the
	// prompt at startup). Same assembly function as ensurePolicyConfigMap, so the
	// hash always matches the written system.txt.
	systemTxt, err := r.assembleSystemPrompt(ctx, agent)
	if err != nil {
		return fmt.Errorf("assembling system prompt for deployment hash: %w", err)
	}
	existing := &appsv1.Deployment{}
	err = r.Get(ctx, types.NamespacedName{Name: agent.Name, Namespace: agent.Namespace}, existing)
	if err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	created := apierrors.IsNotFound(err)
	desired, err := r.desiredDeployment(ctx, agent, existing, created, deploymentInputs{mulling: mulling, triage: triage, policyCMName: policyCMName, promptHash: hashString(systemTxt)})
	if err != nil {
		return err
	}
	if err := controllerutil.SetControllerReference(agent, desired, r.Scheme); err != nil {
		return fmt.Errorf("setting owner ref on Deployment: %w", err)
	}
	if created {
		return r.Create(ctx, desired)
	}
	desiredHash := computeDeploymentHash(desired)
	if !deploymentNeedsUpdate(existing, desired, desiredHash) {
		return nil
	}
	existing.Spec = desired.Spec
	existing.Labels = desired.Labels
	if existing.Annotations == nil {
		existing.Annotations = map[string]string{}
	}
	existing.Annotations[deploymentHashAnnotation] = desiredHash
	syncNativeToolsAnnotation(existing, desired)
	return r.Update(ctx, existing)
}

// deploymentInputs are the per-reconcile picks and hashes a desired Deployment is built from.
type deploymentInputs struct {
	mulling, triage          *modelPick
	policyCMName, promptHash string
}

// desiredDeployment builds the Deployment the Agent should have. The pod's model env is a seed:
// set once when the Deployment is created and kept as it is, so a ModelServer joining or leaving
// never changes the template. A runtime that reads the model binding takes the choice from
// there; an older one runs on the seed.
func (r *AgentReconciler) desiredDeployment(ctx context.Context, agent *kubemootv1alpha1.Agent, existing *appsv1.Deployment, created bool, in deploymentInputs) (*appsv1.Deployment, error) {
	mulling, triage := in.mulling, in.triage
	if usesSidecar(agent) {
		d, err := r.buildSidecarDeployment(ctx, agent, mulling, triage, in.policyCMName, in.promptHash)
		if err != nil {
			r.recordHarnessError(ctx, agent, err)
		}
		return d, err
	}
	seedM, seedT := seedPicks(existing, created, mulling, triage)
	d := r.buildDeployment(ctx, agent, seedM, seedT, in.policyCMName, in.promptHash)
	d.Labels = buildDeploymentLabels(agent, mulling, triage)
	return d, nil
}

// coordinatorStrategy is how a coordinator Deployment rolls: Recreate, so the old and new pod
// never overlap, or RollingUpdate when leases let replicas share the crew's threads.
func coordinatorStrategy(leases bool) appsv1.DeploymentStrategy {
	if leases {
		return appsv1.DeploymentStrategy{Type: appsv1.RollingUpdateDeploymentStrategyType}
	}
	return appsv1.DeploymentStrategy{Type: appsv1.RecreateDeploymentStrategyType}
}

// deploymentNeedsUpdate reports whether the live Deployment differs from the desired one.
func deploymentNeedsUpdate(existing, desired *appsv1.Deployment, desiredHash string) bool {
	currentHash := existing.Annotations[deploymentHashAnnotation]
	// Independently of the spec hash, check whether Deployment.metadata.Labels
	// diverge from desired. The spec hash covers Spec.Template.Labels (those
	// match the pod selector) but NOT the top-level Deployment metadata
	// labels. countAssignedAgents in ModelServerReconciler queries on the
	// top-level labels via label selectors — they must reflect the latest
	// scheduling decision even when no spec change otherwise warrants an
	// update. The server bindings are Deployment-only labels, so a changed
	// binding is recorded here without touching the pod template.
	labelsChanged := !maps.Equal(existing.Labels, desired.Labels)
	// The spec hash covers the pod template + replicas but NOT Spec.Strategy, so a
	// coordinator switching to Recreate (see buildDeployment) must reconcile even
	// when the template is unchanged. Only fires when the operator sets an explicit
	// strategy (coordinators), so non-coordinators with a defaulted strategy are
	// never needlessly updated.
	strategyChanged := desired.Spec.Strategy.Type != "" &&
		existing.Spec.Strategy.Type != desired.Spec.Strategy.Type
	return currentHash != desiredHash || labelsChanged || strategyChanged
}

// syncNativeToolsAnnotation makes the native-tools annotation follow the Agent: set in sidecar
// mode, gone in legacy mode.
func syncNativeToolsAnnotation(existing, desired *appsv1.Deployment) {
	if v, ok := desired.Annotations[annoNativeTools]; ok {
		existing.Annotations[annoNativeTools] = v
		return
	}
	delete(existing.Annotations, annoNativeTools)
}

func (r *AgentReconciler) buildDeployment(ctx context.Context, agent *kubemootv1alpha1.Agent, mulling, triage *modelPick, policyCMName, promptHash string) *appsv1.Deployment {
	replicas, port, image, serviceAccountName := r.resolveDeploymentParams(agent)
	env := r.buildEnvVars(ctx, agent, modelSeedEnvVars(mulling, triage), port)
	labelsMap := buildDeploymentLabels(agent, mulling, triage)

	volumeMounts := []corev1.VolumeMount{{
		Name:      "policy",
		MountPath: "/etc/kubemoot/policy",
		ReadOnly:  true,
	}}
	volumes := []corev1.Volume{{
		Name: "policy",
		VolumeSource: corev1.VolumeSource{
			ConfigMap: &corev1.ConfigMapVolumeSource{
				LocalObjectReference: corev1.LocalObjectReference{Name: policyCMName},
				Optional:             pointerTo(true),
			},
		},
	}}

	// Skills volume: crew agents get the per-crew skills ConfigMap mounted at a
	// fixed path. The mount is optional so a crew with no skills (ConfigMap not
	// yet created by SkillReconciler) never blocks pod startup. Agents with no
	// crew label have no skills ConfigMap, so skip the mount entirely.
	if crew := agent.Labels[labelCrew]; crew != "" {
		skillsCMName := "crew-" + crew + "-skills"
		volumeMounts = append(volumeMounts, corev1.VolumeMount{
			Name:      skillsVolumeName,
			MountPath: skillsMountPath,
			ReadOnly:  true,
		})
		volumes = append(volumes, corev1.Volume{
			Name: skillsVolumeName,
			VolumeSource: corev1.VolumeSource{
				ConfigMap: &corev1.ConfigMapVolumeSource{
					LocalObjectReference: corev1.LocalObjectReference{Name: skillsCMName},
					Optional:             pointerTo(true),
				},
			},
		})
	}

	// The Moot store's token, for an agent of the Moot's namespace: the runtime presents it to keep memory.
	if r.MemoryStore.of(agent.Namespace) != nil {
		volume, mount := storeTokenWiring()
		volumes = append(volumes, volume)
		volumeMounts = append(volumeMounts, mount)
	}

	// The tool gateway's token, for an agent of a namespace that has one: the runtime presents it on every tool call.
	if r.toolTokenWanted(ctx, agent) {
		volume, mount := toolGatewayTokenWiring()
		volumes = append(volumes, volume)
		volumeMounts = append(volumeMounts, mount)
	}

	// The token for calls between crews, for an agent of a namespace that has a server that takes one: the
	// runtime presents it to the tool gateway, which sends it on only to that server.
	if source := r.peerTokenSource(ctx, agent.Namespace); source != nil {
		volume, mount := peerTokenWiring(source)
		volumes = append(volumes, volume)
		volumeMounts = append(volumeMounts, mount)
	}

	d := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:      agent.Name,
			Namespace: agent.Namespace,
			Labels:    labelsMap,
		},
		Spec: appsv1.DeploymentSpec{
			Replicas: &replicas,
			Selector: &metav1.LabelSelector{
				MatchLabels: map[string]string{labelAgent: agent.Name},
			},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: podLabels(agent)},
				Spec: corev1.PodSpec{
					ServiceAccountName: serviceAccountName,
					RuntimeClassName:   r.podRuntimeClass(agent),
					// An agent calls no Kubernetes API; only a named ServiceAccount keeps a token.
					AutomountServiceAccountToken: automountTokenForAgent(agent, serviceAccountName),
					ImagePullSecrets:             r.imagePullSecrets(),
					Containers: []corev1.Container{{
						Name:            "agent",
						Image:           image,
						ImagePullPolicy: corev1.PullIfNotPresent,
						Env:             env,
						Ports: []corev1.ContainerPort{{
							Name:          portNameHTTP,
							ContainerPort: port,
						}},
						VolumeMounts: volumeMounts,
						ReadinessProbe: &corev1.Probe{
							ProbeHandler: corev1.ProbeHandler{
								HTTPGet: &corev1.HTTPGetAction{
									Path: "/q/health/ready",
									Port: intstr.FromInt32(port),
								},
							},
							InitialDelaySeconds: 5,
							PeriodSeconds:       10,
						},
					}},
					Volumes: volumes,
				},
			},
		},
	}
	// Coordinators own the crew's single durable request consumer (request-<crew>).
	// A RollingUpdate briefly overlaps the old and new pod; both reset that consumer
	// and delete it out from under each other, churning 409 Consumer Deleted and
	// dropping in-flight requests. A single-replica coordinator must roll with
	// Recreate (terminate old, THEN start new) so the pods never overlap. Queued
	// requests persist in the stream and the new pod processes them; nothing drops.
	// See the [[Coordinator NATS Consumer 409 Deleted]] note.
	// With leases on (KubemootConfig spec.coordinator.lease) only the replica holding the crew's
	// pump lease resets the consumer, and the old pod hands its thread leases over when it stops,
	// so the pods may overlap and the coordinator rolls with RollingUpdate.
	r.setCoordinatorStrategy(d, agent)

	var override *corev1.ResourceRequirements
	if agent.Spec.Deployment != nil {
		override = agent.Spec.Deployment.Resources
	}
	d.Spec.Template.Spec.Containers[0].Resources = r.agentContainerResources("", override)
	if crew := agent.Labels[labelCrew]; crew != "" {
		id := agentIdentity(agent)
		applyBusCreds(&d.Spec.Template.Spec, AgentSecretName(crew, agent.Name, meshcontract.ComponentAgent),
			id.InboxPrefix(meshcontract.ComponentAgent), "agent")
	}
	// Prompt hash on the pod template: changing it rolls the pod (agents cache
	// the system prompt at startup) and feeds computeDeploymentHash so a
	// PromptModule-only edit triggers a Deployment update.
	if d.Spec.Template.Annotations == nil {
		d.Spec.Template.Annotations = map[string]string{}
	}
	d.Spec.Template.Annotations[promptHashAnnotation] = promptHash
	if d.Annotations == nil {
		d.Annotations = map[string]string{}
	}
	d.Annotations[deploymentHashAnnotation] = computeDeploymentHash(d)
	return d
}

// imagePullSecrets returns the pull secrets KubemootConfig declares for operator-managed
// workloads; nil when none are configured (the public registry needs none).
func (r *AgentReconciler) imagePullSecrets() []corev1.LocalObjectReference {
	if r.ConfigCache == nil {
		return nil
	}
	return r.ConfigCache.GetImagePullSecrets()
}

// resolveDeploymentParams derives replicas, port, image, and serviceAccountName
// from the Agent spec, KubemootConfig, and defaults (Agent.spec.deployment wins).
func (r *AgentReconciler) resolveDeploymentParams(agent *kubemootv1alpha1.Agent) (replicas, port int32, image, serviceAccountName string) {
	replicas = int32(1)
	port = int32(8080)
	// Image preference: Agent.spec.deployment.image > KubemootConfig.spec.images.agentRuntime > hardcoded :latest fallback.
	image = defaultAgentRuntimeImage
	if r.ConfigCache != nil {
		if configured := r.ConfigCache.GetAgentRuntimeImage(); configured != "" {
			image = configured
		}
	}
	if agent.Spec.Deployment != nil {
		if agent.Spec.Deployment.Replicas > 0 {
			replicas = agent.Spec.Deployment.Replicas
		}
		if limit := r.coordinatorReplicasLimit(agent); limit > 0 && replicas > limit {
			replicas = limit
		}
		if agent.Spec.Deployment.Port > 0 {
			port = agent.Spec.Deployment.Port
		}
		if agent.Spec.Deployment.Image != "" {
			image = agent.Spec.Deployment.Image
		}
		serviceAccountName = agent.Spec.Deployment.ServiceAccountName
	}
	if agent.Spec.Asleep {
		replicas = 0
	}
	return replicas, port, image, agentServiceAccount(agent, serviceAccountName)
}

// buildDeploymentLabels builds the Deployment labels, including the per-phase
// server bindings used by ModelServerReconciler to count the agents each
// server hosts. The server labels live on the Deployment only: the pod
// template carries podLabels, so a binding change never rolls the pod. The
// selector uses neither.
func buildDeploymentLabels(agent *kubemootv1alpha1.Agent, mulling, triage *modelPick) map[string]string {
	labelsMap := podLabels(agent)
	if mulling != nil && mulling.Server != nil {
		labelsMap[labelMullingServer] = mulling.Server.Name
	}
	if triage != nil && triage.Server != nil {
		labelsMap[labelTriageServer] = triage.Server.Name
	}
	return labelsMap
}

// podLabels are the labels on the Deployment's pod template: identity only,
// nothing that follows scheduling decisions.
func podLabels(agent *kubemootv1alpha1.Agent) map[string]string {
	labelsMap := map[string]string{
		"app":                         agent.Name,
		"app.kubernetes.io/name":      agent.Name,
		"app.kubernetes.io/component": "agent",
		"app.kubernetes.io/part-of":   partOfValue,
		labelAgent:                    agent.Name,
	}
	if crew, ok := agent.Labels[labelCrew]; ok {
		labelsMap[labelCrew] = crew
	}
	return labelsMap
}

// Deployment labels recording which ModelServer each phase is bound to.
const (
	labelMullingServer = "kubemoot.ai/mulling-server"
	labelTriageServer  = "kubemoot.ai/triage-server"
)

// skillsMountPath is the fixed volume-mount path for the per-crew skills
// ConfigMap. The agent-runtime reads this via KUBEMOOT_SKILLS_DIR so the
// mount path and the runtime read path cannot drift.
const skillsMountPath = "/app/config/skills"

// buildEnvVars constructs the KUBEMOOT_* env list for the agent runtime.
//
// Nothing in it follows which ModelServers exist: the model choice it carries is the seed the
// Deployment was created with (see seedPicks), kept in the positions the choice always had so an
// operator upgrade rolls nothing. The live choice reaches the runtime in the policy ConfigMap's
// model binding, which the pod reads at call time.
func (r *AgentReconciler) buildEnvVars(ctx context.Context, agent *kubemootv1alpha1.Agent, seed modelChoiceEnv, port int32) []corev1.EnvVar {
	crew := agent.Labels[labelCrew]
	env := baseAgentEnvVars(agent, crew, seed, port)
	env = append(env, seed.Candidates...)
	env = append(env, r.placementPolicyEnvVar(ctx, agent))
	env = append(env, r.qualityEvidenceEnvVars(ctx, agent)...)
	env = append(env, r.placementServiceEnvVars()...)
	env = append(env, r.otlpEnvVars()...)
	ws := r.workspaceFor(ctx, agent)
	env = append(env, agentModelEnvVars(agent, ws.tools)...)
	env = append(env, agentDiscussRelevanceEnvVars(agent)...)
	env = append(env, r.agentDiscussRoleEnvVars(ctx, agent, crew)...)
	env = append(env, r.agentGatewayEnvVars(ctx, agent)...)
	env = append(env, r.ragSourceEnvVars(ctx, agent)...)
	// Crew agents get the skills dir env so the agent-runtime read path
	// matches the mount without the path being hardcoded in the Java code.
	if crew != "" {
		env = append(env, corev1.EnvVar{
			Name:  "KUBEMOOT_SKILLS_DIR",
			Value: skillsMountPath,
		})
	}

	// User-provided env on Agent.spec.deployment.env wins via append-last semantics.
	if agent.Spec.Deployment != nil {
		env = append(env, agent.Spec.Deployment.Env...)
	}
	// Crew working-memory config (Crew.spec.memory) → agent env. Defaults
	// applied when the Crew or its memory block is absent. See [[Crew Working Memory]].
	env = append(env, r.memoryEnvVars(ctx, agent.Namespace)...)
	env = append(env, r.crewOnlyMemoryEnv(ctx, agent)...)
	env = append(env, r.defaultTimeZoneEnvVars(ctx, agent.Namespace)...)
	env = append(env, agentIdentityEnv(r.mootOfNamespace(ctx, agent.Namespace))...)
	env = append(env, r.claimsSourcedEnvVars(ctx, agent.Namespace)...)

	return env
}

// mootOfNamespace is the Moot of a namespace, which says whether its agents are told who is asking,
// or nil when there is none or it cannot be read. A read that fails behaves as no Moot, which tells
// the agents nothing: the safe side, and the next reconcile reads it again.
func (r *AgentReconciler) mootOfNamespace(ctx context.Context, namespace string) *kubemootv1alpha1.Moot {
	moot, err := mootOf(ctx, r.Client, namespace)
	if err != nil {
		return nil
	}
	return moot
}

// crewOf is the Crew of a namespace (a crew maps to a namespace), or nil when there is none or the
// list cannot be read.
func (r *AgentReconciler) crewOf(ctx context.Context, namespace string) *kubemootv1alpha1.Crew {
	list := &kubemootv1alpha1.CrewList{}
	if err := r.List(ctx, list, client.InNamespace(namespace)); err != nil || len(list.Items) == 0 {
		return nil
	}
	return &list.Items[0]
}

// envDefaultTimeZone carries Crew.spec.defaultTimeZone to the agent-runtime.
const envDefaultTimeZone = "KUBEMOOT_DEFAULT_TIME_ZONE"

// defaultTimeZoneEnvVars emits the crew's default time zone, the zone in which the crew
// states the date for an asker whose client sent none. A crew that declares none gets no
// variable, so the runtime falls back to UTC.
func (r *AgentReconciler) defaultTimeZoneEnvVars(ctx context.Context, namespace string) []corev1.EnvVar {
	crew := r.crewOf(ctx, namespace)
	if crew == nil {
		return nil
	}
	return defaultTimeZoneEnv(crew)
}

// defaultTimeZoneEnv is the env var for the crew's default zone, or nothing when it declares none.
func defaultTimeZoneEnv(crew *kubemootv1alpha1.Crew) []corev1.EnvVar {
	zone := strings.TrimSpace(crew.Spec.DefaultTimeZone)
	if zone == "" {
		return nil
	}
	return []corev1.EnvVar{{Name: envDefaultTimeZone, Value: zone}}
}

// claimsSourcedEnvVars emits the crew's switch of claims that point to their sources: the
// variable only when the Crew sets spec.claims.sourced, so a crew that does not has the same
// environment as before.
func (r *AgentReconciler) claimsSourcedEnvVars(ctx context.Context, namespace string) []corev1.EnvVar {
	return claimsSourcedEnv(r.crewOf(ctx, namespace))
}

// claimsSourcedEnv is the variable for a Crew that sets spec.claims.sourced, and nothing for a
// Crew that does not, a Crew with no claims block, or no Crew.
func claimsSourcedEnv(crew *kubemootv1alpha1.Crew) []corev1.EnvVar {
	if crew == nil || crew.Spec.Claims == nil || !crew.Spec.Claims.Sourced {
		return nil
	}
	return []corev1.EnvVar{{Name: claims.EnvSourced, Value: valueTrue}}
}

// agentNATSURL is the NATS endpoint handed to agent pods: the operator's own
// NATS_URL (the chart's nats.url), so agents and operator always share one server.
// The in-cluster default applies only when the operator has none.
func agentNATSURL() string {
	if url := os.Getenv("NATS_URL"); url != "" {
		return url
	}
	return defaultNATSURL
}

// fieldPathNamespace is the downward-API field holding a pod's namespace.
const fieldPathNamespace = "metadata.namespace"

// namespaceEnvVar sets KUBEMOOT_NAMESPACE from the downward API, the namespace
// every Kubemoot subject and key a workload builds is scoped to.
func namespaceEnvVar() corev1.EnvVar {
	return corev1.EnvVar{
		Name: crewscope.NamespaceEnv,
		ValueFrom: &corev1.EnvVarSource{
			FieldRef: &corev1.ObjectFieldSelector{FieldPath: fieldPathNamespace},
		},
	}
}

// baseAgentEnvVars returns the always-present KUBEMOOT_* env plus the crew-version
// provenance var (when the crew chart stamped it).
func baseAgentEnvVars(agent *kubemootv1alpha1.Agent, crew string, seed modelChoiceEnv, port int32) []corev1.EnvVar {
	env := []corev1.EnvVar{
		{Name: "KUBEMOOT_AGENT_NAME", Value: agent.Name},
		{Name: "KUBEMOOT_AGENT_TYPE", Value: stringOrDefault(string(agent.Spec.Type), "chat")},
		{Name: "KUBEMOOT_AGENT_DESCRIPTION", Value: agent.Spec.Description},
		{Name: "KUBEMOOT_CREW", Value: crew},
		namespaceEnvVar(),
		{Name: "KUBEMOOT_SYSTEM_PROMPT_FILE", Value: "/etc/kubemoot/policy/system.txt"},
	}
	// The model values of the seed; with none (no model was feasible yet) the runtime starts
	// without them and takes its defaults.
	env = append(env, seed.Bound...)
	env = append(env, corev1.EnvVar{Name: "QUARKUS_HTTP_PORT", Value: fmt.Sprintf("%d", port)})
	// The engine type of the static endpoint, so the runtime's fallback model asks that engine to
	// stop thinking the way the engine understands.
	env = append(env, seed.Engine...)
	env = append(env, corev1.EnvVar{Name: "KUBEMOOT_NATS_URL", Value: agentNATSURL()})
	// Crew chart version (provenance): the crew Helm chart stamps
	// kubemoot.ai/crew-version on every CR via its labels helper. Surface it to the
	// runtime so the coordinator can record which crew VERSION produced a thread.
	// Absent for hand-applied (e.g. kmoot-scaffolded) crews - omit then.
	if crewVersion := agent.Labels[crewVersionLabel]; crewVersion != "" {
		env = append(env, corev1.EnvVar{Name: "KUBEMOOT_CREW_VERSION", Value: crewVersion})
	}
	return env
}

// agentModelEnvVars returns the optional model-tuning and tool-filter env vars
// (temperature, max tokens, think, enabled/disabled tools).
func agentModelEnvVars(agent *kubemootv1alpha1.Agent, tools workspaceTools) []corev1.EnvVar {
	var env []corev1.EnvVar
	if temp := agent.Spec.Temperature; temp != "" {
		env = append(env, corev1.EnvVar{Name: "KUBEMOOT_MODEL_TEMPERATURE", Value: temp})
	}
	if agent.Spec.MaxTokens > 0 {
		env = append(env, corev1.EnvVar{Name: "KUBEMOOT_MODEL_MAX_TOKENS", Value: fmt.Sprintf("%d", agent.Spec.MaxTokens)})
	}
	if agent.Spec.Think != nil {
		env = append(env, corev1.EnvVar{Name: "KUBEMOOT_MODEL_THINK", Value: strconv.FormatBool(*agent.Spec.Think)})
	}
	if len(tools.enabled) > 0 {
		env = append(env, corev1.EnvVar{Name: "KUBEMOOT_ENABLED_TOOLS", Value: strings.Join(tools.enabled, ",")})
	}
	if len(tools.disabled) > 0 {
		env = append(env, corev1.EnvVar{Name: "KUBEMOOT_DISABLED_TOOLS", Value: strings.Join(tools.disabled, ",")})
	}
	return env
}

// agentDiscussRelevanceEnvVars returns the discuss keyword/relevance/role/summary
// env vars derived from the agent's discuss-relevance and triage spec.
func agentDiscussRelevanceEnvVars(agent *kubemootv1alpha1.Agent) []corev1.EnvVar {
	var env []corev1.EnvVar
	if len(agent.Spec.DiscussKeywords) > 0 {
		env = append(env, corev1.EnvVar{Name: "KUBEMOOT_DISCUSS_KEYWORDS", Value: strings.Join(agent.Spec.DiscussKeywords, ",")})
	}
	if agent.Spec.DiscussRelevance != nil {
		if agent.Spec.DiscussRelevance.Mode != "" {
			env = append(env, corev1.EnvVar{Name: "KUBEMOOT_DISCUSS_RELEVANCE_MODE", Value: agent.Spec.DiscussRelevance.Mode})
		}
		if agent.Spec.DiscussRelevance.PromptHint != "" {
			env = append(env, corev1.EnvVar{Name: "KUBEMOOT_DISCUSS_RELEVANCE_PROMPT_HINT", Value: agent.Spec.DiscussRelevance.PromptHint})
		}
	}
	if agent.Spec.DiscussRole != "" {
		env = append(env, corev1.EnvVar{Name: "KUBEMOOT_DISCUSS_ROLE", Value: agent.Spec.DiscussRole})
	}
	if agent.Spec.Work != "" {
		env = append(env, corev1.EnvVar{Name: "KUBEMOOT_WORK", Value: fitnessscript.NormalizeWork(agent.Spec.Work)})
	}
	if agent.Spec.TriageSummary != "" {
		env = append(env, corev1.EnvVar{Name: "KUBEMOOT_TRIAGE_SUMMARY", Value: agent.Spec.TriageSummary})
	}
	return env
}

// agentDiscussRoleEnvVars derives the DiscussionOrchestrator/DiscussionSubscriber
// gates and (for coordinators) the resume-search endpoint + analyst flag, plus the
// discuss-channels subscription set.
//
// The agent-runtime reads kubemoot.discuss.coordinator (default false) and
// kubemoot.discuss.tooler (default true). Without these, the
// orchestrator/subscriber bail out at startup and no discussion happens.
func (r *AgentReconciler) agentDiscussRoleEnvVars(ctx context.Context, agent *kubemootv1alpha1.Agent, crew string) []corev1.EnvVar {
	var env []corev1.EnvVar
	if agent.Spec.DiscussRole == roleCoordinator {
		env = append(env,
			corev1.EnvVar{Name: "KUBEMOOT_DISCUSS_COORDINATOR", Value: valueTrue},
			corev1.EnvVar{Name: "KUBEMOOT_DISCUSS_TOOLER", Value: valueFalse},
		)
		// Point the coordinator at its crew's resume query service so the
		// DiscussionOrchestrator vector pre-filter (resume_sync.go provisions the
		// per-crew RAGSource + query service crew-<crew>-resumes-query). Absent
		// endpoint → agent-runtime falls back to keyword self-selection.
		env = append(env, corev1.EnvVar{
			Name:  "KUBEMOOT_RESUME_SEARCH_ENDPOINT",
			Value: resumeSearchEndpoint(r.ConfigCache.GetQueryServiceEngine(), agent, crew),
		})
		env = append(env, onboardingEnabledEnvVars(ctx)...)
		env = append(env, r.coordinatorEventLogEnvVars()...)
		env = append(env, r.coordinatorResumeEnvVars()...)
		env = append(env, r.coordinatorLeaseEnvVars()...)
		env = append(env, r.coordinatorReviewEnvVars(ctx, agent)...)
		env = append(env, r.coordinatorRecruitEnvVars(ctx, agent)...)
		env = append(env, r.coordinatorRatifyEnvVars(ctx, agent)...)
		env = append(env, r.coordinatorRecheckEnvVars(ctx, agent)...)
		// If the crew declares any analyst-role agent, the coordinator must run
		// the REVIEW phase (where analysts self-select) rather than taking the
		// single-agree fast path that skips it.
		if r.crewHasAnalysts(ctx, agent.Namespace) {
			env = append(env, corev1.EnvVar{Name: "KUBEMOOT_DISCUSS_HAS_ANALYSTS", Value: valueTrue})
		}
	}
	// A researcher keeps its discussion subscriber, like a tooler: when the
	// coordinator convenes it, it answers, and its signals carry role=researcher,
	// which the coordinator folds into the synthesis without counting them toward
	// settling. Disabling the subscriber left a convened researcher silent.
	// Every agent records its verdict with the signal tool its crew's archetype declares.
	env = append(env, r.agentSignalEnvVars(ctx, agent)...)
	// DiscussChannels feeds the orchestrator/subscriber's NATS subscription set.
	if len(agent.Spec.DiscussChannels) > 0 {
		env = append(env, corev1.EnvVar{Name: "KUBEMOOT_DISCUSS_CHANNELS", Value: strings.Join(agent.Spec.DiscussChannels, ",")})
	}
	return env
}

// agentGatewayEnvVars wires the agent-runtime to a crew MCPGateway when one exists
// in the namespace, switching McpClientService into gateway mode.
//
// Without this, agents fall through to direct mode with an empty server list and
// report "0 tools".
func (r *AgentReconciler) agentGatewayEnvVars(ctx context.Context, agent *kubemootv1alpha1.Agent) []corev1.EnvVar {
	route, ok := r.toolRouteOf(ctx, agent.Namespace)
	if !ok {
		return nil
	}
	env := []corev1.EnvVar{
		{Name: "KUBEMOOT_GATEWAY_ENABLED", Value: valueTrue},
		{Name: "KUBEMOOT_GATEWAY_ENDPOINT", Value: route.endpoint},
	}
	if r.peerTokenSource(ctx, agent.Namespace) != nil {
		env = append(env, corev1.EnvVar{Name: envPeerTokenFile, Value: peerTokenFile})
	}
	if route.viaProxy {
		env = append(env, corev1.EnvVar{Name: envToolGatewayTokenFile, Value: toolGatewayTokenFile})
	}
	return env
}

// crewHasAnalysts reports whether any Agent in the namespace declares
// discuss-role=analyst. A crew maps to a namespace, so a namespace-scoped list
// is the crew roster. The coordinator uses this to keep the REVIEW phase (where
// analysts self-select) instead of taking the single-agree fast path.
func (r *AgentReconciler) crewHasAnalysts(ctx context.Context, namespace string) bool {
	list := &kubemootv1alpha1.AgentList{}
	if err := r.List(ctx, list, client.InNamespace(namespace)); err != nil {
		return false
	}
	for i := range list.Items {
		if list.Items[i].Spec.DiscussRole == "analyst" && !isTemplate(&list.Items[i]) {
			return true
		}
	}
	return false
}

// applyMemoryOverrides overlays the crew's CrewMemoryConfig onto the default
// memory settings in place. A nil config (no Crew or no memory block) leaves the
// defaults untouched; an explicit false on the pointer bool is honoured. How many
// facts are kept, and for how long, is the Moot store's own setting.
func applyMemoryOverrides(m *kubemootv1alpha1.CrewMemoryConfig, enabled *bool, injectLimit *int32) {
	if m == nil {
		return
	}
	if m.Enabled != nil {
		*enabled = *m.Enabled
	}
	if m.InjectLimit > 0 {
		*injectLimit = m.InjectLimit
	}
}

// personMemoryEnv is whether the agent runtime is told to keep facts about people: only when the
// installer opted in with a usable retention. Whether the store accepts them, and for how long it
// keeps them, is the store's own setting.
func personMemoryEnv(crew *kubemootv1alpha1.Crew) bool {
	_, on, err := retention.PersonMemory(crew)
	return err == nil && on
}

// memoryEnvVars resolves the agent's crew memory config and emits the KUBEMOOT_MEMORY_* env the
// agent runtime reads: whether memory is on, how many facts are shown, whether the crew keeps facts
// about people, and, when the Moot store serves the agent's namespace, where the store is and the
// file its token is in. Without a store the runtime has no address and keeps no memory.
func (r *AgentReconciler) memoryEnvVars(ctx context.Context, namespace string) []corev1.EnvVar {
	enabled, injectLimit := true, int32(8)
	personEnabled := false
	if crew := r.crewOf(ctx, namespace); crew != nil {
		applyMemoryOverrides(crew.Spec.Memory, &enabled, &injectLimit)
		personEnabled = personMemoryEnv(crew)
	}
	env := []corev1.EnvVar{
		{Name: "KUBEMOOT_MEMORY_PERSON_SCOPE_ENABLED", Value: fmt.Sprintf("%t", personEnabled)},
		{Name: "KUBEMOOT_MEMORY_ENABLED", Value: fmt.Sprintf("%t", enabled)},
		{Name: "KUBEMOOT_MEMORY_INJECT_LIMIT", Value: fmt.Sprintf("%d", injectLimit)},
	}
	if store := r.MemoryStore.of(namespace); store != nil {
		env = append(env,
			corev1.EnvVar{Name: "KUBEMOOT_MEMORY_STORE_URL", Value: store.URL()},
			corev1.EnvVar{Name: "KUBEMOOT_MEMORY_STORE_TOKEN_FILE", Value: mootstore.PodTokenFile})
	}
	return env
}

// findCrewGateway returns the first MCPGateway CR in the given namespace,
// along with its service name and port. The Service that the MCPGateway
// reconciler creates shares the gateway's name; the port comes from spec
// (defaulting to 8080).
//
// With several gateways the first by name wins, and a terminating gateway is
// skipped, so the pick is deterministic and the Agent controller's MCPGateway
// watch (create, delete, start of deletion, port change) covers every event that
// can change it.
//
// Returns ok=false when no gateway exists in the namespace. We don't fail
// reconciliation on absence - agents without a gateway just run with the
// direct-mode default (empty MCP server list, 0 tools).
func (r *AgentReconciler) findCrewGateway(ctx context.Context, namespace string) (name string, port int32, ok bool) {
	list := &kubemootv1alpha1.MCPGatewayList{}
	if err := r.List(ctx, list, client.InNamespace(namespace)); err != nil {
		// Logged at debug — an unreadable list shouldn't block agent reconciliation.
		logf.FromContext(ctx).V(1).Info("list MCPGateways failed; agent will run without gateway wiring",
			"namespace", namespace, "err", err)
		return "", 0, false
	}
	gw := selectCrewGateway(list.Items)
	if gw == nil {
		return "", 0, false
	}
	return gw.Name, gatewayToolPort(gw), true
}

// selectCrewGateway picks the crew's gateway from the MCPGateways of its
// namespace: the first by name, skipping a terminating one. Nil when none is left.
func selectCrewGateway(items []kubemootv1alpha1.MCPGateway) *kubemootv1alpha1.MCPGateway {
	var gw *kubemootv1alpha1.MCPGateway
	for i := range items {
		cand := &items[i]
		if cand.DeletionTimestamp.IsZero() && (gw == nil || cand.Name < gw.Name) {
			gw = cand
		}
	}
	return gw
}

// ensureService creates or updates a ClusterIP Service for the agent.
func (r *AgentReconciler) ensureService(ctx context.Context, agent *kubemootv1alpha1.Agent) error {
	port := int32(8080)
	if agent.Spec.Deployment != nil && agent.Spec.Deployment.Port > 0 {
		port = agent.Spec.Deployment.Port
	}
	desired := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      agent.Name,
			Namespace: agent.Namespace,
			Labels: map[string]string{
				labelManagedBy: managedByValue,
				labelAgent:     agent.Name,
			},
		},
		Spec: corev1.ServiceSpec{
			Selector: map[string]string{labelAgent: agent.Name},
			Ports: []corev1.ServicePort{{
				Name:       portNameHTTP,
				Port:       port,
				TargetPort: intstr.FromInt32(port),
			}},
			Type: corev1.ServiceTypeClusterIP,
		},
	}
	if err := controllerutil.SetControllerReference(agent, desired, r.Scheme); err != nil {
		return err
	}
	existing := &corev1.Service{}
	err := r.Get(ctx, types.NamespacedName{Name: agent.Name, Namespace: agent.Namespace}, existing)
	if apierrors.IsNotFound(err) {
		return r.Create(ctx, desired)
	}
	if err != nil {
		return err
	}
	existing.Spec.Ports = desired.Spec.Ports
	existing.Spec.Selector = desired.Spec.Selector
	return r.Update(ctx, existing)
}

// refreshStatus updates Agent.status based on the scheduling outcome.
func (r *AgentReconciler) refreshStatus(ctx context.Context, agent *kubemootv1alpha1.Agent, mulling, triage *modelPick) error {
	port := int32(8080)
	if agent.Spec.Deployment != nil && agent.Spec.Deployment.Port > 0 {
		port = agent.Spec.Deployment.Port
	}
	agent.Status.Phase = "Running"
	agent.Status.Ready = true
	agent.Status.Endpoint = fmt.Sprintf("http://%s.%s.svc.cluster.local:%d", agent.Name, agent.Namespace, port)
	agent.Status.Message = fmt.Sprintf("mulling=%s@%s; triage=%s@%s",
		mulling.ModelID, mulling.Server.Name, triage.ModelID, triage.Server.Name)
	syncModelDegraded(agent, mulling, triage)
	if msg, held := runtimeClassHold(agent.Status.Conditions); held {
		agent.Status.Phase = phasePending
		agent.Status.Ready = false
		agent.Status.Message = msg
	}
	if agent.Spec.Asleep {
		agent.Status.Phase = phaseAsleep
		agent.Status.Ready = false
		agent.Status.Message = "asleep: the workload is held at zero replicas and the Agent, its credentials and its memory stay"
	}
	return r.Status().Update(ctx, agent)
}

// ----- helpers --------------------------------------------------------------

func stringOrDefault(s, dflt string) string {
	if s == "" {
		return dflt
	}
	return s
}

func pointerTo[T any](v T) *T { return &v }

// SetupWithManager registers the reconciler.
func (r *AgentReconciler) SetupWithManager(mgr ctrl.Manager) error {
	r.Scheme = mgr.GetScheme()
	return ctrl.NewControllerManagedBy(mgr).
		For(&kubemootv1alpha1.Agent{}).
		Owns(&appsv1.Deployment{}).
		Owns(&corev1.Service{}).
		Owns(&corev1.ConfigMap{}).
		Owns(&networkingv1.NetworkPolicy{}).
		// A query service, placement service or named Service appearing or changing updates
		// the egress rule built from it.
		Watches(&corev1.Service{}, enqueueAgentsForService(mgr.GetClient())).
		// Re-reconcile every Agent when KubemootConfig changes so an
		// agentRuntime image bump (e.g. via chart upgrade) propagates
		// to the Deployment spec without per-Agent annotation or
		// operator restart. Closes the [[Operator Does Not Propagate
		// KubemootConfig Image Bumps]] gap. See kubemootconfig_propagation.go.
		Watches(
			&kubemootv1alpha1.KubemootConfig{},
			enqueueAllOnKubemootConfigChange(mgr.GetClient(), r.ConfigCache,
				func() client.ObjectList { return &kubemootv1alpha1.AgentList{} },
				"agent"),
		).
		// Re-reconcile a crew's Agents when its CrewSchedulingPolicy changes so an
		// edited rule (e.g. a triage `prefer` block) re-derives each agent's
		// per-phase model binding immediately, not on the next resync.
		Watches(
			&kubemootv1alpha1.CrewSchedulingPolicy{},
			enqueueAgentsOnCSPChange(mgr.GetClient()),
		).
		// Re-reconcile the coordinators when a MootArchetype changes so an edited
		// review block reaches the crews that use it. See agent_env_review.go.
		Watches(
			&kubemootv1alpha1.MootArchetype{},
			enqueueAgentsOnArchetypeChange(mgr.GetClient()),
			builder.WithPredicates(predicate.GenerationChangedPredicate{}),
		).
		// Re-reconcile an Agent when a PromptModule it references changes so an
		// edited prompt re-renders system.txt AND rolls the pod (via the prompt
		// hash in the Deployment pod template), instead of staying inert until
		// the next unrelated change. See promptmodule_propagation.go.
		Watches(
			&kubemootv1alpha1.PromptModule{},
			enqueueAgentsOnPromptModuleChange(mgr.GetClient()),
		).
		// Re-reconcile the Agents in a namespace when its Models are added, removed,
		// relabeled, or become usable, so each binding and candidate list follows
		// the Models that exist. See model_propagation.go.
		Watches(
			&kubemootv1alpha1.Model{},
			enqueueNamespaceAgents[*kubemootv1alpha1.Model](mgr.GetClient(), "Model"),
			builder.WithPredicates(modelBindingChanged()),
		).
		// Re-reconcile the Agents that can use a ModelServer when its model catalog
		// changes (a model appears, goes away, is relabeled, or the server's
		// readiness changes), so bindings follow the cluster's models with no edit in
		// the crew. See catalog_propagation.go.
		Watches(
			&kubemootv1alpha1.ModelServer{},
			enqueueAgentsOnCatalogChange(mgr.GetClient()),
			builder.WithPredicates(catalogChanged()),
		).
		// Re-reconcile a crew's coordinator when one of its specialists is added,
		// changed, or removed, so the crew's resumes (and so selection) include it.
		// See agent_resume_propagation.go.
		Watches(
			&kubemootv1alpha1.Agent{},
			enqueueCoordinatorOnSpecialistChange(mgr.GetClient()),
			builder.WithPredicates(specialistResumeChanged()),
		).
		// Re-reconcile an Agent when a RAGSource it references reports a new query
		// endpoint or changes its query service, so the agent's RAG env follows.
		// See ragsource_propagation.go.
		Watches(
			&kubemootv1alpha1.RAGSource{},
			enqueueAgentsOnRAGSourceChange(mgr.GetClient()),
			builder.WithPredicates(ragSourceEndpointChanged()),
		).
		// Re-reconcile a namespace's Agents when its MCPGateway appears, goes away,
		// or changes port, so agents created before the gateway get its endpoint.
		// See gateway_propagation.go.
		Watches(
			&kubemootv1alpha1.MCPGateway{},
			enqueueNamespaceAgents[*kubemootv1alpha1.MCPGateway](mgr.GetClient(), "MCPGateway"),
			builder.WithPredicates(gatewayWiringChanged()),
		).
		// Re-reconcile a namespace's Agents when its Crew's workspace default, default time zone or
		// exposure of the caller changes, so their access and environment follow it.
		Watches(
			&kubemootv1alpha1.Crew{},
			enqueueNamespaceAgents[*kubemootv1alpha1.Crew](mgr.GetClient(), "Crew"),
			builder.WithPredicates(crewAgentWiringChanged()),
		).
		// Re-reconcile a namespace's Agents when its Moot changes whether they are told who is asking.
		Watches(
			&kubemootv1alpha1.Moot{},
			enqueueNamespaceAgents[*kubemootv1alpha1.Moot](mgr.GetClient(), "Moot"),
			builder.WithPredicates(mootAgentWiringChanged()),
		).
		// Re-reconcile a namespace's Agents when an Agent in onboarding mode appears or goes, so a
		// coordinator's reply-onboard hint follows whether the crew has an onboarding agent.
		Watches(
			&kubemootv1alpha1.Agent{},
			enqueueNamespaceAgents[*kubemootv1alpha1.Agent](mgr.GetClient(), "Agent"),
			builder.WithPredicates(onboardingAgentChanged()),
		).
		// Re-reconcile a namespace's Agents when an MCPServer appears or changes, so the
		// WorkspaceAccessResolved condition follows whether a workspace server exists and
		// the ToolsResolved condition follows the tools the servers offer.
		Watches(
			&kubemootv1alpha1.MCPServer{},
			enqueueNamespaceAgents[*kubemootv1alpha1.MCPServer](mgr.GetClient(), "MCPServer"),
			builder.WithPredicates(predicate.Or(workspaceServerChanged(), serverToolsChanged())),
		).
		// Re-reconcile the Agents that ask for a RuntimeClass when it is created or
		// deleted, so the RuntimeClassAvailable condition and the held Deployment follow
		// the cluster with no timer. See agent_runtimeclass.go.
		Watches(
			&nodev1.RuntimeClass{},
			r.runtimeClassWatch(),
			builder.WithPredicates(runtimeClassAppearsOrGoes()),
		).
		Complete(r)
}

// automountTokenForAgent decides whether an agent's pod gets a ServiceAccount token. The crew's own
// ServiceAccount, which the operator makes, is like the default account: the agents have no business with
// the Kubernetes API, and the token they present to the Moot store is a projected one.
func automountTokenForAgent(agent *kubemootv1alpha1.Agent, serviceAccountName string) *bool {
	if crew := agent.Labels[labelCrew]; crew != "" && serviceAccountName == crewAgentServiceAccount(crew) &&
		(agent.Spec.Deployment == nil || agent.Spec.Deployment.ServiceAccountName == "") {
		return boolPtr(false)
	}
	return automountTokenFor(serviceAccountName)
}

// agentServiceAccount is the ServiceAccount an agent runs as: the one it names, else its crew's own, so the
// Moot's store can tell its agents from another crew's. An agent in no crew runs as the namespace default.
func agentServiceAccount(agent *kubemootv1alpha1.Agent, named string) string {
	if named == "" && agent.Labels[labelCrew] != "" {
		return crewAgentServiceAccount(agent.Labels[labelCrew])
	}
	return named
}

// engineType is the engine type of the pick's model server, empty when it is not known.
func (p *modelPick) engineType() string {
	if p == nil {
		return ""
	}
	if p.Server != nil && p.Server.Spec.Type != "" {
		return string(p.Server.Spec.Type)
	}
	return p.EngineType
}
