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
	"sigs.k8s.io/controller-runtime/pkg/client"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

func seatName() string { return madeName(poolTemplate, "req-00000001") }

// readySeat is a fixture whose seat is made and Ready.
func readySeat(t *testing.T, extra ...client.Object) *recruitFixture {
	t.Helper()
	f := newRecruitFixture(t, poolMoot(nil), append([]client.Object{seatRecruitment(poolTemplate)}, extra...)...)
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
	return &kubemootv1alpha1.MootArchetype{ObjectMeta: metav1.ObjectMeta{Name: defaultArchetypeName},
		Spec: kubemootv1alpha1.MootArchetypeSpec{Recruit: &kubemootv1alpha1.ArchetypeRecruit{Scope: scope}}}
}

func subcrewFixture(t *testing.T, extra ...client.Object) *recruitFixture {
	t.Helper()
	def := poolCrew(poolDefinition, "", false)
	policy := &kubemootv1alpha1.CrewSchedulingPolicy{ObjectMeta: metav1.ObjectMeta{Name: "scribe-policy", Namespace: poolNS},
		Spec: kubemootv1alpha1.CrewSchedulingPolicySpec{CrewRef: poolDefinition, ArchetypeRef: "custom"}}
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
	if len(crew.OwnerReferences) < 2 {
		t.Errorf("owner references %v, want the parent crew, the Moot and the Recruitment", crew.OwnerReferences)
	}
}

// assertPolicyCopied checks the definition's scheduling policy was copied and keyed to the sub-crew.
func assertPolicyCopied(t *testing.T, f *recruitFixture, crew string) {
	t.Helper()
	policy := &kubemootv1alpha1.CrewSchedulingPolicy{}
	key := types.NamespacedName{Namespace: poolNS, Name: madeName("scribe-policy", "req-00000001")}
	if err := f.r.Get(context.Background(), key, policy); err != nil || policy.Spec.CrewRef != crew || policy.Spec.ArchetypeRef != "custom" {
		t.Errorf("the definition's policy was not copied to the sub-crew: %v %+v", err, policy.Spec)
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
	assertPolicyCopied(t, f, name)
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
