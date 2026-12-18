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
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

func seatName() string { return madeName(poolTemplate, "req-00000001") }

// readySeat is a fixture whose seat is made and Ready.
func readySeat(t *testing.T) *recruitFixture {
	t.Helper()
	f := newRecruitFixture(t, poolMoot(nil), seatRecruitment(poolTemplate))
	f.until(kubemootv1alpha1.RecruitmentSeating)
	f.step()
	f.markReady(seatName())
	f.until(kubemootv1alpha1.RecruitmentReady)
	return f
}

type actionLedger struct{ actions []string }

func (l *actionLedger) Namespace() string { return poolNS }
func (l *actionLedger) AppendAudit(_ context.Context, _, action string, _ []string) error {
	l.actions = append(l.actions, action)
	return nil
}

func TestRecruitRetiresWhenItsConversationEndsAndWritesOneLedgerEntry(t *testing.T) {
	ledger := &actionLedger{}
	f := readySeat(t)
	f.r.Ledger = func(string) CrewLedger { return ledger }
	f.conv.state = ConversationEnded
	rec := f.until(kubemootv1alpha1.RecruitmentRetired)
	if rec.Status.Reason != reasonRetireEnd {
		t.Errorf("reason %s", rec.Status.Reason)
	}
	if _, err := f.agent(seatName()); !apierrors.IsNotFound(err) {
		t.Errorf("the Agent was kept: %v", err)
	}
	f.step()
	if len(ledger.actions) != 1 || ledger.actions[0] != ledgerRecruitRetired {
		t.Errorf("ledger %v, want one %s", ledger.actions, ledgerRecruitRetired)
	}
}

// Promotion is a person's act: the recruit loses its owner reference and its recruited-for annotation, and stays.
func TestRecruitPromotedOnlyByAPersonKeepsItsAgentAndDropsTheOwner(t *testing.T) {
	f := readySeat(t)
	if f.step().Status.Phase != kubemootv1alpha1.RecruitmentReady {
		t.Fatal("a recruit with no person's promotion left Ready")
	}
	rec := f.get()
	rec.Annotations = map[string]string{annoRecruitPromote: "true"}
	if err := f.r.Update(context.Background(), rec); err != nil {
		t.Fatal(err)
	}
	f.until(kubemootv1alpha1.RecruitmentPromoted)
	seat, err := f.agent(seatName())
	if err != nil {
		t.Fatalf("the promoted Agent was deleted: %v", err)
	}
	if len(seat.OwnerReferences) != 0 || seat.Annotations[annoRecruitedFor] != "" || seat.Annotations[annoTemplateFrom] != poolTemplate {
		t.Errorf("owners %v annotations %v", seat.OwnerReferences, seat.Annotations)
	}
}

// A request over a limit is refused with its reason, and nothing is retired to make room.
func TestRequestOverALimitIsRefused(t *testing.T) {
	limit := poolMoot(func(c *kubemootv1alpha1.MootCrews) {
		c.Limits = &kubemootv1alpha1.MootLimits{MaxAgentsPerCrew: poolPtr(int32(1))}
	})
	f := newRecruitFixture(t, limit, seatRecruitment(poolTemplate))
	if rec := f.until(kubemootv1alpha1.RecruitmentRefused); rec.Status.Reason != ReasonOverMaxAgents {
		t.Errorf("reason %s", rec.Status.Reason)
	}
}

// archetypeAllowing is the default archetype with a recruit block that lets a request ask for scope.
func archetypeAllowing(scope kubemootv1alpha1.ArchetypeRecruitScope) *kubemootv1alpha1.MootArchetype {
	return &kubemootv1alpha1.MootArchetype{ObjectMeta: metav1.ObjectMeta{Name: fallbackMootArchetype},
		Spec: kubemootv1alpha1.MootArchetypeSpec{Recruit: &kubemootv1alpha1.ArchetypeRecruit{Scope: scope}}}
}

func subcrewFixture(t *testing.T, extra ...client.Object) *recruitFixture {
	t.Helper()
	def := poolCrew(poolDefinition, "", false)
	def.Spec.Archetype = &kubemootv1alpha1.CrewArchetypeRef{Name: "custom"}
	policy := &kubemootv1alpha1.CrewSchedulingPolicy{ObjectMeta: metav1.ObjectMeta{Name: "scribe-policy", Namespace: poolNS},
		Spec: kubemootv1alpha1.CrewSchedulingPolicySpec{Rules: []kubemootv1alpha1.SchedulingRule{{Phase: phaseMulling}}}}
	def.Spec.SchedulingPolicyRef = policy.Name
	objs := make([]client.Object, 0, 6+len(extra))
	objs = append(objs, subcrewRecruitment(), def, archetypeAllowing(kubemootv1alpha1.ArchetypeRecruitBoth), recruitAgent("reviewer", poolDefinition, recruitTool), policy,
		poolSuite(poolDefinition, kubemootv1alpha1.CrewFitnessSuitePhaseCompleted, 5))
	return newRecruitFixture(t, poolMoot(nil), append(objs, extra...)...)
}

// assertSubcrewShape checks the formed crew: ephemeral, tied to its parent, with a purpose and several owners.
func assertSubcrewShape(t *testing.T, crew *kubemootv1alpha1.Crew) {
	t.Helper()
	life := crew.Spec.Lifecycle
	if life == nil || life.Mode != kubemootv1alpha1.CrewLifecycleEphemeral || life.Parent != recruitTable || life.FormerHash == "" || crew.Spec.Purpose == "" {
		t.Errorf("lifecycle %+v purpose %q", life, crew.Spec.Purpose)
	}
	if crew.Spec.Archetype == nil || crew.Spec.Archetype.Name != "custom" {
		t.Errorf("the sub-crew runs on %+v, want its definition's archetype custom", crew.Spec.Archetype)
	}
	if len(crew.OwnerReferences) < 2 {
		t.Errorf("owner references %v, want the parent crew, the Moot and the Recruitment", crew.OwnerReferences)
	}
}

// assertPolicyShared checks the sub-crew names the definition's scheduling policy and that no copy of the
// policy was made: any number of crews share one policy.
func assertPolicyShared(t *testing.T, f *recruitFixture, crew *kubemootv1alpha1.Crew) {
	t.Helper()
	if crew.Spec.SchedulingPolicyRef != "scribe-policy" {
		t.Errorf("the sub-crew names policy %q, want its definition's scribe-policy", crew.Spec.SchedulingPolicyRef)
	}
	list := &kubemootv1alpha1.CrewSchedulingPolicyList{}
	if err := f.r.List(context.Background(), list, client.InNamespace(poolNS)); err != nil || len(list.Items) != 1 {
		t.Errorf("want the one shared policy and no copy: %v %d", err, len(list.Items))
	}
}

func TestRecruitmentFormsAnEphemeralSubcrewFromACopyOfItsDefinition(t *testing.T) {
	f := subcrewFixture(t)
	f.until(kubemootv1alpha1.RecruitmentForming)
	f.step()
	name := madeName(poolDefinition, "req-00000001")
	crew := &kubemootv1alpha1.Crew{}
	if err := f.r.Get(context.Background(), types.NamespacedName{Namespace: poolNS, Name: name}, crew); err != nil {
		t.Fatalf("the sub-crew was not formed: %v", err)
	}
	assertSubcrewShape(t, crew)
	copyAgent, err := f.agent(madeName("reviewer", "req-00000001"))
	if err != nil || copyAgent.Labels[labelCrew] != name {
		t.Fatalf("copied agent: %v %+v", err, copyAgent)
	}
	assertPolicyShared(t, f, crew)
	f.markReady(copyAgent.Name)
	if rec := f.until(kubemootv1alpha1.RecruitmentReady); rec.Status.Crew != name {
		t.Errorf("crew %q, want %q", rec.Status.Crew, name)
	}
}

func TestSubcrewMemoryCrewOnlyIsMarkedOnTheCrew(t *testing.T) {
	rec := subcrewRecruitment()
	rec.Spec.Memory = kubemootv1alpha1.RecruitmentMemoryCrewOnly
	def := poolCrew(poolDefinition, "", false)
	c := subcrew(rec, def, "x-1")
	if c.Annotations[annoMemoryScope] != "crew-only" {
		t.Errorf("annotations %v", c.Annotations)
	}
	rec.Spec.Memory = kubemootv1alpha1.RecruitmentMemoryMoot
	if _, marked := subcrew(rec, def, "x-1").Annotations[annoMemoryScope]; marked {
		t.Error("the default memory scope was marked crew-only")
	}
}

// A sub-crew retires by its Recruitment's mark, and the Recruitment is Retired once the crew is gone.
func TestSubcrewRetiresByMarkThenWhenTheCrewIsGone(t *testing.T) {
	f := subcrewFixture(t)
	f.until(kubemootv1alpha1.RecruitmentForming)
	f.step()
	f.markReady(madeName("reviewer", "req-00000001"))
	f.until(kubemootv1alpha1.RecruitmentReady)
	f.conv.state = ConversationEnded
	if f.step().Status.Phase != kubemootv1alpha1.RecruitmentReady {
		t.Fatal("retired before the crew was gone")
	}
	name := madeName(poolDefinition, "req-00000001")
	crew := &kubemootv1alpha1.Crew{}
	if err := f.r.Get(context.Background(), types.NamespacedName{Namespace: poolNS, Name: name}, crew); err != nil || crew.Annotations[annoRecruitRetire] == "" {
		t.Fatalf("the crew was not marked: %v %v", err, crew.Annotations)
	}
	if err := f.r.Delete(context.Background(), crew); err != nil {
		t.Fatal(err)
	}
	f.until(kubemootv1alpha1.RecruitmentRetired)
}

// A crew formed by recruitment never asks for its write-up on an idle window: only its mark does.
func TestRecruitedCrewHasNoIdleWindow(t *testing.T) {
	crew := poolCrew("sub-1", recruitTable, true)
	crew.Labels = map[string]string{labelRecruitment: recruitName}
	crew.CreationTimestamp = metav1.Unix(1, 0)
	now := metav1.Unix(1, 0).Add(1000 * DefaultIdleWindow)
	if d := decideLifecycle(crew, LifecycleSettings{}, now); d.step != stepWait {
		t.Errorf("an idle recruited crew: step %v, want wait", d.step)
	}
	crew.Annotations = map[string]string{annoRecruitRetire: recruitName}
	if d := decideLifecycle(crew, LifecycleSettings{}, now); d.step != stepAsk {
		t.Errorf("a marked recruited crew: step %v, want ask", d.step)
	}
	crew.Labels = nil
	crew.Annotations = nil
	if d := decideLifecycle(crew, LifecycleSettings{}, now); d.step != stepAsk {
		t.Errorf("an idle ephemeral crew of the Moot keeps its window: step %v, want ask", d.step)
	}
}

type statusPublish struct {
	subject string
	payload map[string]any
}

type statusPublisher struct{ got *[]statusPublish }

func (p statusPublisher) Publish(subject string, payload interface{}) error {
	*p.got = append(*p.got, statusPublish{subject, payload.(map[string]any)})
	return nil
}

// The requesting coordinator is told each phase change on its lifecycle subject, with ids and the reason only.
func TestRecruitmentTellsTheCoordinatorEachPhaseChange(t *testing.T) {
	var got []statusPublish
	f := newRecruitFixture(t, poolMoot(nil), seatRecruitment("ghost"))
	f.r.StatusPublisherIn = func(string) busPublisher { return statusPublisher{&got} }
	f.until(kubemootv1alpha1.RecruitmentRefused)
	if len(got) == 0 {
		t.Fatal("nothing was published")
	}
	last := got[len(got)-1]
	if last.subject != "kubemoot.lifecycle."+poolNS+"."+recruitTable+".recruit.operator" {
		t.Errorf("subject %s", last.subject)
	}
	meta := last.payload["metadata"].(map[string]any)
	if meta["phase"] != "Refused" || meta["reason"] != ReasonTemplateMissing || meta["requestId"] != "req-00000001" {
		t.Errorf("metadata %v", meta)
	}
	for _, k := range []string{"question", "brief", "principal"} {
		if _, ok := meta[k]; ok {
			t.Errorf("metadata carries %s", k)
		}
	}
}

// endConversation records on the Recruitment that its conversation ended, as the door and the retention cleanup do.
func endConversation(t *testing.T, f *recruitFixture) {
	t.Helper()
	rec := f.get()
	rec.Status.ConversationEnded = true
	if err := f.r.Status().Update(context.Background(), rec); err != nil {
		t.Fatal(err)
	}
}

// A conversation recorded as ended retires its recruits through the reconciler, with no conversation source wired.
func TestRecruitRetiresThroughTheReconcilerWhenTheRecruitmentRecordsTheConversationEnded(t *testing.T) {
	f := readySeat(t)
	f.r.Conversations = nil
	if rec := f.step(); rec.Status.Phase != kubemootv1alpha1.RecruitmentReady {
		t.Fatalf("phase %s, want Ready while the conversation is open", rec.Status.Phase)
	}
	endConversation(t, f)
	if rec := f.until(kubemootv1alpha1.RecruitmentRetired); rec.Status.Reason != reasonRetireEnd {
		t.Errorf("reason %s", rec.Status.Reason)
	}
	if _, err := f.agent(seatName()); !apierrors.IsNotFound(err) {
		t.Errorf("the Agent was kept: %v", err)
	}
}

// A Ready recruitment that is not marked asks for no later reconcile: a clock decides nothing.
func TestAReadyRecruitmentIsNotRequeuedByAClock(t *testing.T) {
	f := readySeat(t)
	f.r.Conversations = nil
	res, err := f.r.Reconcile(context.Background(), ctrl.Request{NamespacedName: types.NamespacedName{Namespace: poolNS, Name: recruitName}})
	if err != nil || res.RequeueAfter != 0 {
		t.Errorf("result %+v %v, want none", res, err)
	}
}

// With no conversation source wired in, the requesting crew's threads decide: a crew that is gone ends it.
func TestRecruitReadsTheCrewsThreadsWhenConversationsIsUnset(t *testing.T) {
	f := readySeat(t)
	f.r.Conversations = nil
	if rec := f.step(); rec.Status.Phase != kubemootv1alpha1.RecruitmentReady {
		t.Fatalf("phase %s, want Ready while the crew has its thread", rec.Status.Phase)
	}
	crew := &kubemootv1alpha1.Crew{}
	if err := f.r.Get(context.Background(), types.NamespacedName{Namespace: poolNS, Name: recruitTable}, crew); err != nil {
		t.Fatal(err)
	}
	if err := f.r.Delete(context.Background(), crew); err != nil {
		t.Fatal(err)
	}
	f.until(kubemootv1alpha1.RecruitmentRetired)
}

func (f *recruitFixture) reconcileNamed(name string) *kubemootv1alpha1.Recruitment {
	f.t.Helper()
	key := types.NamespacedName{Namespace: poolNS, Name: name}
	if _, err := f.r.Reconcile(context.Background(), ctrl.Request{NamespacedName: key}); err != nil {
		f.t.Fatalf("reconcile %s: %v", name, err)
	}
	rec := &kubemootv1alpha1.Recruitment{}
	if err := f.r.Get(context.Background(), key, rec); err != nil {
		f.t.Fatal(err)
	}
	return rec
}

// Two requests that arrive together at an allowance of one are judged one after the other: the first is
// admitted, and the second is refused because the first has passed admission.
func TestTwoRequestsTogetherAtAnAllowanceOfOneAdmitOneAndRefuseOne(t *testing.T) {
	one := int32(1)
	archetype := &kubemootv1alpha1.MootArchetype{ObjectMeta: metav1.ObjectMeta{Name: fallbackMootArchetype},
		Spec: kubemootv1alpha1.MootArchetypeSpec{Recruit: &kubemootv1alpha1.ArchetypeRecruit{MaxPerDiscussion: &one}}}
	second := seatRecruitment(poolTemplate)
	second.Name, second.UID, second.Spec.RequestID = "r-second", "uid-2", "req-00000002"
	f := newRecruitFixture(t, poolMoot(nil), seatRecruitment(poolTemplate), second, archetype)
	f.reconcileNamed(recruitName)
	f.reconcileNamed("r-second")
	if got := f.reconcileNamed(recruitName).Status.Phase; got == kubemootv1alpha1.RecruitmentRefused || got == kubemootv1alpha1.RecruitmentPending {
		t.Errorf("the first request is %s, want it admitted", got)
	}
	rec := f.reconcileNamed("r-second")
	if rec.Status.Phase != kubemootv1alpha1.RecruitmentRefused || rec.Status.Reason != ReasonOverMaxPerDiscussion {
		t.Errorf("the second request is %s (%s), want Refused for %s", rec.Status.Phase, rec.Status.Reason, ReasonOverMaxPerDiscussion)
	}
}

// With no recruit block the archetype sets no per-thread limit, so a second request on the thread is admitted.
func TestNoRecruitBlockSetsNoPerThreadLimit(t *testing.T) {
	second := seatRecruitment(poolTemplate)
	second.Name, second.UID, second.Spec.RequestID = "r-second", "uid-2", "req-00000002"
	f := newRecruitFixture(t, poolMoot(nil), seatRecruitment(poolTemplate), second)
	f.reconcileNamed(recruitName)
	f.reconcileNamed("r-second")
	f.reconcileNamed(recruitName)
	if rec := f.reconcileNamed("r-second"); rec.Status.Phase == kubemootv1alpha1.RecruitmentRefused {
		t.Errorf("refused for %s with no limit set", rec.Status.Reason)
	}
}
