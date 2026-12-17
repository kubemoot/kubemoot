/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package controller

import (
	"context"
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"sigs.k8s.io/controller-runtime/pkg/client"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// The reasons AdmitFormation refuses with. Each refusal has one constant.
const (
	// ReasonFormationOff: the Moot may not form crews on its own (spec.crews.formation.enabled is not true).
	ReasonFormationOff = "FormationOff"
	// ReasonMootDeleting: the Moot is being deleted.
	ReasonMootDeleting = "MootDeleting"
	// ReasonDefinitionMissing: the request names no crew definition, or the namespace holds none by that name.
	ReasonDefinitionMissing = "DefinitionMissing"
	// ReasonNoBaseline: the crew definition has no recorded fitness baseline.
	ReasonNoBaseline = "NoBaseline"
	// ReasonBaselineStale: the crew definition's fitness baseline measured an older revision of it.
	ReasonBaselineStale = "BaselineStale"
	// ReasonTemplateMissing: a template the request names does not exist.
	ReasonTemplateMissing = "TemplateMissing"
	// ReasonTemplateNotInPool: the template exists but the pool's selector does not select it.
	ReasonTemplateNotInPool = "TemplateNotInPool"
	// ReasonOverMaxCrews: the Moot holds as many crews as spec.crews.limits.maxCrews allows.
	ReasonOverMaxCrews = "OverMaxCrews"
	// ReasonOverMaxAgents: the crew would hold more agents than maxAgentsPerCrew allows.
	ReasonOverMaxAgents = "OverMaxAgents"
	// ReasonOverMaxDepth: the crew would sit deeper in a parent chain than maxDepth allows.
	ReasonOverMaxDepth = "OverMaxDepth"
	// ReasonQuotaHeadroom: the namespace's ResourceQuota has not the pods the crew needs. The request waits.
	ReasonQuotaHeadroom = "QuotaHeadroom"
	// ReasonNeedsApproval: the formation fits every limit and waits for the person the approval mode names.
	ReasonNeedsApproval = "NeedsApproval"
	// ReasonAdmitted: the formation fits every limit and needs no approval.
	ReasonAdmitted = "Admitted"
)

// resourcePods is the ResourceQuota resource that bounds pods.
const resourcePods corev1.ResourceName = "pods"

// FormationRequest is what a formation asks the pool for.
type FormationRequest struct {
	// Definition is the name of the standing Crew (possibly dormant) the crew is formed from.
	Definition string
	// Template is the name of the template Agent a recruit copies, when the request names one.
	Template string
	// Agents is how many agents the crew would hold (and so how many pods it needs).
	Agents int32
	// Parent is the crew that forms this one as a sub-crew; empty when the Moot forms it.
	Parent string

	// The fields below are set by a request for help (AdmitRecruitment); a formation the Moot makes leaves
	// them empty.

	// Scope is agent (a seat) or crew (an independent sub-crew); empty for a formation by the Moot.
	Scope kubemootv1alpha1.RecruitScope
	// Crew is the crew whose coordinator asked.
	Crew string
	// ThreadID is the thread the request serves.
	ThreadID string
	// RequestID is the request, so a count of the thread's requests leaves the request itself out.
	RequestID string
	// Templates are the template Agents a seat copies.
	Templates []string
	// MaxPerDiscussion is the archetype's limit on requests honored per thread, resolved by the caller (the
	// default is 1); 0 honors none.
	MaxPerDiscussion int32
	// AllowedScope is what the archetype lets a request ask for: agent (a seat), crew (a sub-crew) or both,
	// resolved by the caller (the default is agent).
	AllowedScope kubemootv1alpha1.ArchetypeRecruitScope
}

// Decision is the answer of AdmitFormation. It never creates anything.
type Decision struct {
	// Allowed is true when the formation fits every limit.
	Allowed bool
	// NeedsApproval is true when Allowed and the approval mode asks a person first.
	NeedsApproval bool
	// Approval is the approval mode in force.
	Approval kubemootv1alpha1.FormationApproval
	// Deferred is true when the refusal is for a state that can change (quota headroom): the request stays a
	// request and is asked again, rather than failing.
	Deferred bool
	// Reason is one of the Reason constants above.
	Reason string
	// Message says why, with the figures.
	Message string
}

// poolView is what the checks read: the policy, the Moot's crews and, when asked, its quota.
type poolView struct {
	moot   *kubemootv1alpha1.Moot
	policy kubemootv1alpha1.EffectiveCrewsPolicy
	req    FormationRequest
	crews  []kubemootv1alpha1.Crew
	// asker is the crew that asked, read by checkRequestingCrew; nil for a formation by the Moot.
	asker  *kubemootv1alpha1.Crew
	reader client.Reader
}

// formationCheck is one test a formation passes. It returns nil to let the formation go on, or the
// refusal.
type formationCheck func(ctx context.Context, v *poolView) *Decision

// formationChecks run in order, and the first refusal is the answer. The approval mode is last: a formation
// that fails any limit is never put to a person.
var formationChecks = []formationCheck{
	checkFormationEnabled,
	checkMootLive,
	checkDefinitionExists,
	checkDefinitionBaseline,
	checkTemplateInPool,
	checkCrewCount,
	checkAgentCount,
	checkDepth,
	checkQuotaHeadroom,
}

// AdmitFormation answers whether the Moot may form a crew now: the formation is on, the crew definition
// has a fitness baseline, the template is in the pool, the limits hold and the namespace's quota has the pods.
// It reads the cluster and creates nothing. A request for help goes through AdmitRecruitment, which adds the
// checks of its scope and runs the same ones.
func AdmitFormation(ctx context.Context, c client.Reader, moot *kubemootv1alpha1.Moot, req FormationRequest) Decision {
	v := &poolView{moot: moot, policy: moot.EffectiveCrews(), req: req, reader: c}
	for _, check := range formationChecks {
		if refusal := check(ctx, v); refusal != nil {
			refusal.Approval = v.policy.Approval
			return *refusal
		}
	}
	return approvalDecision(v.policy.Approval)
}

// runAdmission is the same walk over the checks of a request for help (seatChecks, subcrewChecks): in order,
// the first refusal answers, and the approval is decided last. AdmitFormation keeps its own loop over
// formationChecks, which the rule formation-off-unless-enabled reads. and answers with the first refusal, or with the approval decision.
func runAdmission(ctx context.Context, c client.Reader, moot *kubemootv1alpha1.Moot, req FormationRequest, checks []formationCheck) Decision {
	v := &poolView{moot: moot, policy: moot.EffectiveCrews(), req: req, reader: c}
	for _, check := range checks {
		if refusal := check(ctx, v); refusal != nil {
			refusal.Approval = v.policy.Approval
			return *refusal
		}
	}
	return approvalDecision(v.policy.Approval)
}

// approvalDecision is the answer for a formation that passed every check.
func approvalDecision(mode kubemootv1alpha1.FormationApproval) Decision {
	if mode == kubemootv1alpha1.FormationApprovalNone {
		return Decision{Allowed: true, Approval: mode, Reason: ReasonAdmitted, Message: "the formation fits the pool"}
	}
	return Decision{Allowed: true, NeedsApproval: true, Approval: mode, Reason: ReasonNeedsApproval,
		Message: fmt.Sprintf("the formation fits the pool and waits for approval (%s)", mode)}
}

func refuse(reason, format string, args ...any) *Decision {
	return &Decision{Reason: reason, Message: fmt.Sprintf(format, args...)}
}

// deferRefusal is a refusal for a state that can change (a read that failed now): the request stays a request
// and is asked again, rather than failing for good.
func deferRefusal(reason, format string, args ...any) *Decision {
	d := refuse(reason, format, args...)
	d.Deferred = true
	return d
}

func checkFormationEnabled(_ context.Context, v *poolView) *Decision {
	if v.policy.FormationEnabled {
		return nil
	}
	return refuse(ReasonFormationOff, "Moot %s does not form crews on its own: spec.crews.formation.enabled is not true", v.moot.Name)
}

func checkMootLive(_ context.Context, v *poolView) *Decision {
	if v.moot.DeletionTimestamp.IsZero() {
		return nil
	}
	return refuse(ReasonMootDeleting, "Moot %s is being deleted", v.moot.Name)
}

func checkDefinitionExists(ctx context.Context, v *poolView) *Decision {
	if v.req.Definition == "" {
		return refuse(ReasonDefinitionMissing, "the request names no crew definition")
	}
	crew := &kubemootv1alpha1.Crew{}
	err := v.reader.Get(ctx, client.ObjectKey{Namespace: v.moot.Status.Namespace, Name: v.req.Definition}, crew)
	if apierrors.IsNotFound(err) {
		return refuse(ReasonDefinitionMissing, "crew definition %s does not exist in namespace %s.%s",
			v.req.Definition, v.moot.Status.Namespace, offered(ctx, v, false))
	}
	if err != nil {
		return deferRefusal(ReasonDefinitionMissing, "crew definition %s could not be read: %v", v.req.Definition, err)
	}
	return nil
}

// checkDefinitionBaseline refuses a definition with no recorded fitness baseline: assembly waits until fitness
// can measure what is formed.
func checkDefinitionBaseline(ctx context.Context, v *poolView) *Decision {
	ns := v.moot.Status.Namespace
	def := &kubemootv1alpha1.Crew{}
	if err := v.reader.Get(ctx, client.ObjectKey{Namespace: ns, Name: v.req.Definition}, def); err != nil {
		return deferRefusal(ReasonDefinitionMissing, "crew definition %s could not be read: %v", v.req.Definition, err)
	}
	state, err := fitnessBaseline(ctx, v.reader, ns, v.req.Definition, revisionKey(def))
	if err != nil {
		return deferRefusal(ReasonNoBaseline, "the fitness record of crew definition %s could not be read: %v", v.req.Definition, err)
	}
	switch state {
	case baselineCurrent:
		return nil
	case baselineStale:
		return refuse(ReasonBaselineStale, "crew definition %s changed since its fitness baseline: run its suite again", v.req.Definition)
	}
	return refuse(ReasonNoBaseline, "crew definition %s has no fitness baseline: no CrewFitnessSuite of it has completed", v.req.Definition)
}

func checkTemplateInPool(ctx context.Context, v *poolView) *Decision {
	names := v.req.Templates
	if v.req.Template != "" {
		names = append([]string{v.req.Template}, names...)
	}
	for _, name := range names {
		if refusal := checkOneTemplate(ctx, v, name); refusal != nil {
			return refusal
		}
	}
	return nil
}

func checkOneTemplate(ctx context.Context, v *poolView, name string) *Decision {
	tmpl := &kubemootv1alpha1.Agent{}
	err := v.reader.Get(ctx, client.ObjectKey{Namespace: v.moot.Status.Namespace, Name: name}, tmpl)
	if apierrors.IsNotFound(err) || (err == nil && !tmpl.Spec.Template) {
		return refuse(ReasonTemplateMissing, "template %s does not exist in namespace %s.%s",
			name, v.moot.Status.Namespace, offered(ctx, v, true))
	}
	if err != nil {
		return deferRefusal(ReasonTemplateMissing, "template %s could not be read: %v", name, err)
	}
	if !templateSelected(v.policy.Templates, tmpl) {
		return refuse(ReasonTemplateNotInPool, "template %s is not selected by spec.crews.pool.templates.%s",
			name, offered(ctx, v, true))
	}
	return nil
}

// offered names what a request for help may ask for in place of what it named: the templates the pool selects, or
// the standing crews a sub-crew is formed from, each with its description, so the one that asked learns the
// options from the refusal. It is empty when the catalog cannot be read.
func offered(ctx context.Context, v *poolView, templates bool) string {
	catalog, err := buildRecruitCatalog(ctx, v.reader, v.moot, v.moot.Status.Namespace, v.req.Crew)
	if err != nil {
		return ""
	}
	if templates {
		return " Templates on offer: " + describeOptions(catalog.Templates) + "."
	}
	return " Crew definitions on offer: " + describeOptions(catalog.Definitions) + "."
}

// describeOptions is the options as "name (description)" in a list, or "none".
func describeOptions(opts []RecruitOption) string {
	if len(opts) == 0 {
		return "none"
	}
	parts := make([]string, 0, len(opts))
	for _, o := range opts {
		if o.Description == "" {
			parts = append(parts, o.Name)
			continue
		}
		parts = append(parts, fmt.Sprintf("%s (%s)", o.Name, o.Description))
	}
	return strings.Join(parts, "; ")
}

func checkCrewCount(ctx context.Context, v *poolView) *Decision {
	crews, err := liveCrews(ctx, v.reader, v.moot.Status.Namespace)
	if err != nil {
		return deferRefusal(ReasonOverMaxCrews, "the crews of namespace %s could not be listed: %v", v.moot.Status.Namespace, err)
	}
	v.crews = crews
	if int32(len(crews)) >= v.policy.MaxCrews {
		return refuse(ReasonOverMaxCrews, "%d crews, limit %d (standing crews count)", len(crews), v.policy.MaxCrews)
	}
	return nil
}

func checkAgentCount(_ context.Context, v *poolView) *Decision {
	if v.req.Agents > v.policy.MaxAgentsPerCrew {
		return refuse(ReasonOverMaxAgents, "%d agents, limit %d per crew", v.req.Agents, v.policy.MaxAgentsPerCrew)
	}
	return nil
}

func checkDepth(_ context.Context, v *poolView) *Decision {
	depth := crewDepth(v.crews, v.req.Parent) + 1
	if v.req.Parent == "" {
		depth = 1
	}
	if depth > v.policy.MaxDepth {
		return refuse(ReasonOverMaxDepth, "a crew under %s would sit %d deep, limit %d", v.req.Parent, depth, v.policy.MaxDepth)
	}
	return nil
}

func checkQuotaHeadroom(ctx context.Context, v *poolView) *Decision {
	remaining, covered, err := podsRemaining(ctx, v.reader, v.moot.Status.Namespace)
	if err != nil {
		return deferRefusal(ReasonQuotaHeadroom, "the ResourceQuota of namespace %s could not be read: %v", v.moot.Status.Namespace, err)
	}
	if !covered || remaining >= v.req.Agents {
		return nil
	}
	return deferRefusal(ReasonQuotaHeadroom, "the crew needs %d pods and the quota of namespace %s allows %d more", v.req.Agents, v.moot.Status.Namespace, remaining)
}

// liveCrews lists the namespace's crews that are not being deleted.
func liveCrews(ctx context.Context, c client.Reader, namespace string) ([]kubemootv1alpha1.Crew, error) {
	list := &kubemootv1alpha1.CrewList{}
	if err := c.List(ctx, list, client.InNamespace(namespace)); err != nil {
		return nil, err
	}
	live := make([]kubemootv1alpha1.Crew, 0, len(list.Items))
	for i := range list.Items {
		if list.Items[i].DeletionTimestamp.IsZero() {
			live = append(live, list.Items[i])
		}
	}
	return live, nil
}

// crewDepth is the length of the parent chain that ends at the named crew: 1 for a crew with no parent, and 0 for
// a name that is no crew. A chain that loops stops at the first repeat.
func crewDepth(crews []kubemootv1alpha1.Crew, name string) int32 {
	byName := make(map[string]*kubemootv1alpha1.Crew, len(crews))
	for i := range crews {
		byName[crews[i].Name] = &crews[i]
	}
	seen := map[string]bool{}
	var depth int32
	for cur := byName[name]; cur != nil && !seen[cur.Name]; cur = byName[parentOf(cur)] {
		seen[cur.Name] = true
		depth++
	}
	return depth
}

func parentOf(c *kubemootv1alpha1.Crew) string {
	if c.Spec.Lifecycle == nil {
		return ""
	}
	return c.Spec.Lifecycle.Parent
}

// templateSelected reports whether the selector selects the template Agent. A nil selector selects none
// and an empty one selects every template, as in Kubernetes.
func templateSelected(sel *metav1.LabelSelector, tmpl *kubemootv1alpha1.Agent) bool {
	if sel == nil {
		return false
	}
	s, err := metav1.LabelSelectorAsSelector(sel)
	return err == nil && s.Matches(labels.Set(tmpl.Labels))
}

// The state of a crew definition's fitness baseline.
type baselineState int

const (
	baselineNone baselineState = iota
	baselineStale
	baselineCurrent
)

// fitnessBaseline reports the crew definition's baseline: a CrewFitnessSuite of the crew that has run to
// completion with at least one iteration, its judge pass (when it has one) done, and that measured the crew's
// current revision (revision is revisionKey of the crew now). A baseline of an older revision is stale, and a
// suite that is still running, failed or cancelled records none.
func fitnessBaseline(ctx context.Context, c client.Reader, namespace, crew, revision string) (baselineState, error) {
	suites := &kubemootv1alpha1.CrewFitnessSuiteList{}
	if err := c.List(ctx, suites, client.InNamespace(namespace)); err != nil {
		return baselineNone, err
	}
	state := baselineNone
	for i := range suites.Items {
		s := &suites.Items[i]
		if hasFitnessBaseline(s, crew) {
			if s.Status.CrewRevision == revision {
				return baselineCurrent, nil
			}
			state = baselineStale
		}
	}
	return state, nil
}

// hasFitnessBaseline reports whether the suite is a baseline of the crew: it names the crew in CrewRef and
// ran to completion.
func hasFitnessBaseline(s *kubemootv1alpha1.CrewFitnessSuite, crew string) bool {
	return s.Spec.CrewRef == crew && suiteRecordsBaseline(s)
}

func suiteRecordsBaseline(s *kubemootv1alpha1.CrewFitnessSuite) bool {
	st := &s.Status
	if st.Phase != kubemootv1alpha1.CrewFitnessSuitePhaseCompleted || st.IterationsCompleted < 1 {
		return false
	}
	return st.Judge == nil || st.Judge.Phase == kubemootv1alpha1.FitnessJudgePhaseComplete
}

// podsRemaining is the fewest pods any ResourceQuota of the namespace still allows, and false when no
// quota covers pods.
func podsRemaining(ctx context.Context, c client.Reader, namespace string) (int32, bool, error) {
	quotas := &corev1.ResourceQuotaList{}
	if err := c.List(ctx, quotas, client.InNamespace(namespace)); err != nil {
		return 0, false, err
	}
	var least int32
	var covered bool
	for i := range quotas.Items {
		hard, ok := quotas.Items[i].Status.Hard[resourcePods]
		if !ok {
			continue
		}
		used := quotas.Items[i].Status.Used[resourcePods]
		left := int32(max(hard.Value()-used.Value(), 0))
		if !covered || left < least {
			least, covered = left, true
		}
	}
	return least, covered, nil
}
