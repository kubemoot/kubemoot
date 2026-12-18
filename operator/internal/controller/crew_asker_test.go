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
	"errors"
	"fmt"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/crewask"
)

const (
	askTestNS      = "pilot-ns"
	askTestCrew    = "homelab-pilot"
	askTestPolicy  = "quality"
	askTestAllow   = `{"decision":"allow","confidence":0.9,"reason":"well kept"}`
	askTestAllowGW = `{"action":"allow","confidence":0.9,"reason":"well kept"}`
)

// fakeCrew is the crew asker of the tests: it records each question and answers by script.
type fakeCrew struct {
	asked  []crewask.Ref
	prompt string
	reply  string
	err    error
}

func (f *fakeCrew) Ask(_ context.Context, crew crewask.Ref, question string) (string, error) {
	f.asked = append(f.asked, crew)
	f.prompt = question
	return f.reply, f.err
}

func askPolicy(crewNamespace string) *kubemootv1alpha1.MCPQualityPolicy {
	considering := &kubemootv1alpha1.ConsideringConfig{
		Enabled: true, FallbackAction: policyActionDeny, ConfidenceThreshold: "0.7",
		CrewRef: &kubemootv1alpha1.AskedCrewRef{Name: askTestCrew, Namespace: crewNamespace},
	}
	return &kubemootv1alpha1.MCPQualityPolicy{
		ObjectMeta: metav1.ObjectMeta{Name: askTestPolicy, Namespace: askTestNS},
		Spec:       kubemootv1alpha1.MCPQualityPolicySpec{Considering: considering},
	}
}

func askClient(t *testing.T, objs ...client.Object) client.Client {
	t.Helper()
	return fake.NewClientBuilder().WithScheme(gatewayScheme(t)).WithObjects(objs...).
		WithStatusSubresource(&kubemootv1alpha1.MCPQualityPolicy{}, &kubemootv1alpha1.MCPCatalog{}).Build()
}

func reachable(t *testing.T, c client.Client) *metav1.Condition {
	t.Helper()
	got := &kubemootv1alpha1.MCPQualityPolicy{}
	if err := c.Get(context.Background(), types.NamespacedName{Namespace: askTestNS, Name: askTestPolicy}, got); err != nil {
		t.Fatal(err)
	}
	return meta.FindStatusCondition(got.Status.Conditions, conditionTypeEvaluatorReachable)
}

func TestAskedCrewDefaultsToTheOwnersNamespace(t *testing.T) {
	got, err := askedCrew(&kubemootv1alpha1.AskedCrewRef{Name: "a"}, "owner-ns")
	if err != nil || got != (crewask.Ref{Namespace: "owner-ns", Name: "a"}) {
		t.Errorf("default namespace: %v, %v", got, err)
	}
	got, _ = askedCrew(&kubemootv1alpha1.AskedCrewRef{Name: "a", Namespace: "other"}, "owner-ns")
	if got.Namespace != "other" {
		t.Errorf("explicit namespace = %q, want other", got.Namespace)
	}
	if _, err := askedCrew(nil, "ns"); !errors.Is(err, crewask.ErrUnreachable) {
		t.Errorf("no crewRef: %v, want unreachable", err)
	}
}

func TestDefaultCrewAskerAsksThroughTheDoor(t *testing.T) {
	c, ok := defaultCrewAsker().(*crewask.DoorClient)
	if !ok || c.DoorURL("ns1") != "http://moot-door.ns1.svc.cluster.local" || c.Token == nil {
		t.Errorf("default asker = %#v, want the moot-door client of the namespace with a token", defaultCrewAsker())
	}
}

// The catalog's evaluator: the crew answers and the policy says it is reachable.
func TestCatalogEvaluatorAsksTheCrewThroughItsNamespace(t *testing.T) {
	policy := askPolicy("")
	cli := askClient(t, policy)
	crew := &fakeCrew{reply: "reasoning first. " + askTestAllow}
	r := &MCPCatalogReconciler{Client: cli, Crews: crew}

	got, err := r.invokeQualityEvaluator(context.Background(), policy, kubemootv1alpha1.DiscoveredServer{Name: "srv"}, GitHubMetrics{})
	if err != nil || got.Action != policyActionAllow {
		t.Fatalf("decision = %+v, %v", got, err)
	}
	if len(crew.asked) != 1 || crew.asked[0] != (crewask.Ref{Namespace: askTestNS, Name: askTestCrew}) {
		t.Errorf("asked = %v, want the crew in the policy's namespace", crew.asked)
	}
	if !strings.Contains(crew.prompt, `"name":"srv"`) {
		t.Errorf("question = %q, want the server in it", crew.prompt)
	}
	if c := reachable(t, cli); c == nil || c.Status != metav1.ConditionTrue || c.Reason != crewask.ReasonAnswered {
		t.Errorf("condition = %+v, want True Answered", c)
	}
}

var evaluatorFailures = []error{
	fmt.Errorf("%w: the door answered 403", crewask.ErrRefused),
	fmt.Errorf("%w: connection refused", crewask.ErrUnreachable),
	fmt.Errorf("%w: the thread closed with no answer", crewask.ErrNoAnswer),
}

func expectFallbackCondition(t *testing.T, cli client.Client, askErr error) {
	t.Helper()
	reason := crewask.ReasonOf(askErr)
	if c := reachable(t, cli); c == nil || c.Status != metav1.ConditionFalse || c.Reason != reason {
		t.Errorf("condition = %+v, want False %s", c, reason)
	}
}

func TestCatalogEvaluatorFailureAppliesTheFallbackAndSaysWhy(t *testing.T) {
	for _, askErr := range evaluatorFailures {
		t.Run(crewask.ReasonOf(askErr), func(t *testing.T) {
			policy := askPolicy("")
			cli := askClient(t, policy)
			r := &MCPCatalogReconciler{Client: cli, Crews: &fakeCrew{err: askErr}}
			got := r.evaluateConsideringTier(context.Background(), policy, kubemootv1alpha1.DiscoveredServer{Name: "srv"})
			if got.Action != policyActionDeny || !strings.Contains(got.Reason, "using fallback") {
				t.Errorf("decision = %+v, want the deny fallback", got)
			}
			expectFallbackCondition(t, cli, askErr)
		})
	}
}

func TestGatewayEvaluatorFailureAppliesTheFallbackAndSaysWhy(t *testing.T) {
	for _, askErr := range evaluatorFailures {
		t.Run(crewask.ReasonOf(askErr), func(t *testing.T) {
			policy := askPolicy("")
			policy.Spec.Considering.FallbackAction = policyActionAllow
			cli := askClient(t, policy)
			r := &MCPGatewayReconciler{Client: cli, Crews: &fakeCrew{err: askErr}}
			got := r.evaluateConsideringTier(context.Background(), policy, MCPServerMetadata{Name: "srv"})
			if got.Action != policyActionAllow || !strings.Contains(got.Reason, "AI unavailable") {
				t.Errorf("decision = %+v, want the allow fallback", got)
			}
			if c := reachable(t, cli); c != nil {
				t.Errorf("condition = %+v, want none: the catalog controller is its one writer", c)
			}
		})
	}
}

func TestGatewayEvaluatorAsksTheCrewInTheReferencedNamespace(t *testing.T) {
	policy := askPolicy("crews-ns")
	cli := askClient(t, policy)
	crew := &fakeCrew{err: fmt.Errorf("%w: down", crewask.ErrUnreachable)}
	r := &MCPGatewayReconciler{Client: cli, Crews: crew}

	r.evaluateConsideringTier(context.Background(), policy, MCPServerMetadata{Name: "srv"})
	crew.err, crew.reply = nil, askTestAllowGW
	got := r.evaluateConsideringTier(context.Background(), policy, MCPServerMetadata{Name: "srv"})
	if got.Action != policyActionAllow {
		t.Fatalf("decision = %+v, want allow once the crew answers", got)
	}
	if crew.asked[len(crew.asked)-1].Namespace != "crews-ns" {
		t.Errorf("asked = %v, want the crew of the namespace the reference names", crew.asked)
	}
}

// The safety net ends the question; the outcome is still written, on the live parent context.
func TestQualityCrewTimeoutRecordsNoAnswerOnALiveContext(t *testing.T) {
	policy := askPolicy("")
	policy.Spec.Considering.TimeoutSeconds = 1
	cli := askClient(t, policy)
	waiting := askerFunc(func(ctx context.Context, _ crewask.Ref, _ string) (string, error) {
		<-ctx.Done()
		return "", ctx.Err()
	})
	_, err := askQualityCrew(context.Background(), waiting, policy, "q", func(ctx context.Context, askErr error) {
		if ctx.Err() != nil {
			t.Error("recorded on the expired context")
		}
		recordEvaluatorReachable(ctx, cli, nil, policy, askErr)
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v, want the safety net's deadline", err)
	}
	if c := reachable(t, cli); c == nil || c.Status != metav1.ConditionFalse || c.Reason != crewask.ReasonNoAnswer {
		t.Errorf("condition = %+v, want False NoAnswer", c)
	}
}

type askerFunc func(context.Context, crewask.Ref, string) (string, error)

func (f askerFunc) Ask(ctx context.Context, crew crewask.Ref, q string) (string, error) {
	return f(ctx, crew, q)
}

// The condition message is one per reason: a changing detail never rewrites it.
func TestEvaluatorConditionMessageIsStablePerReason(t *testing.T) {
	policy := askPolicy("")
	cli := askClient(t, policy)
	recordEvaluatorReachable(context.Background(), cli, nil, policy, fmt.Errorf("%w: the door answered 403", crewask.ErrRefused))
	first := reachable(t, cli)
	recordEvaluatorReachable(context.Background(), cli, nil, policy, fmt.Errorf("%w: the door answered 401", crewask.ErrRefused))
	second := reachable(t, cli)
	if first.Message != second.Message || strings.Contains(first.Message, "403") || second.LastTransitionTime != first.LastTransitionTime {
		t.Errorf("messages %q then %q, want one stable message and no rewrite", first.Message, second.Message)
	}
	recordEvaluatorReachable(context.Background(), cli, nil, policy, fmt.Errorf("%w: no file", crewask.ErrTokenUnreadable))
	if c := reachable(t, cli); c.Reason != crewask.ReasonTokenUnreadable || c.Status != metav1.ConditionFalse {
		t.Errorf("condition = %+v, want False TokenUnreadable", c)
	}
}

func TestEvaluatorWritesTheConditionOncePerChange(t *testing.T) {
	policy := askPolicy("")
	cli := askClient(t, policy)
	recordEvaluatorReachable(context.Background(), cli, nil, policy, nil)
	first := reachable(t, cli).LastTransitionTime
	recordEvaluatorReachable(context.Background(), cli, nil, policy, nil)
	if got := reachable(t, cli).LastTransitionTime; got != first {
		t.Error("an unchanged condition was written again")
	}
}

func askCatalog(ref *kubemootv1alpha1.AskedCrewRef) *kubemootv1alpha1.MCPCatalog {
	return &kubemootv1alpha1.MCPCatalog{
		ObjectMeta: metav1.ObjectMeta{Name: "cat", Namespace: askTestNS},
		Spec: kubemootv1alpha1.MCPCatalogSpec{
			Type: kubemootv1alpha1.CatalogTypeAgent, URL: "https://example.org/catalog", CrewRef: ref, SyncInterval: "1h",
		},
	}
}

func catalogStatus(t *testing.T, c client.Client) kubemootv1alpha1.MCPCatalogStatus {
	t.Helper()
	got := &kubemootv1alpha1.MCPCatalog{}
	if err := c.Get(context.Background(), types.NamespacedName{Namespace: askTestNS, Name: "cat"}, got); err != nil {
		t.Fatal(err)
	}
	return got.Status
}

func TestAgentCatalogAsksItsCrew(t *testing.T) {
	catalog := askCatalog(&kubemootv1alpha1.AskedCrewRef{Name: askTestCrew})
	cli := askClient(t, catalog)
	crew := &fakeCrew{reply: `{"servers":[{"name":"found","author":"a"}]}`}
	r := &MCPCatalogReconciler{Client: cli, Crews: crew}

	if _, err := r.syncWithAgent(context.Background(), catalog); err != nil {
		t.Fatal(err)
	}
	st := catalogStatus(t, cli)
	if st.Phase != phaseReady || len(st.DiscoveredServers) != 1 || st.DiscoveredServers[0].Name != "found" {
		t.Errorf("status = %+v, want Ready with the server the crew found", st)
	}
	if len(crew.asked) != 1 || crew.asked[0].Namespace != askTestNS {
		t.Errorf("asked = %v", crew.asked)
	}
}

func TestAgentCatalogSaysWhyTheCrewDidNotAnswer(t *testing.T) {
	for _, askErr := range []error{
		fmt.Errorf("%w: 403", crewask.ErrRefused),
		fmt.Errorf("%w: down", crewask.ErrUnreachable),
		fmt.Errorf("%w: none", crewask.ErrNoAnswer),
	} {
		catalog := askCatalog(&kubemootv1alpha1.AskedCrewRef{Name: askTestCrew})
		cli := askClient(t, catalog)
		r := &MCPCatalogReconciler{Client: cli, Crews: &fakeCrew{err: askErr}}
		res, err := r.syncWithAgent(context.Background(), catalog)
		if err != nil {
			t.Fatal(err)
		}
		st := catalogStatus(t, cli)
		if st.Phase != crewask.ReasonOf(askErr) || !strings.Contains(st.Message, askTestCrew) {
			t.Errorf("status = %+v, want phase %s naming the crew", st, crewask.ReasonOf(askErr))
		}
		if res.RequeueAfter <= 0 {
			t.Error("a crew that did not answer is retried on the next pass, never dropped or looped")
		}
	}
}

func TestAgentCatalogWithoutACrewIsAnError(t *testing.T) {
	catalog := askCatalog(nil)
	cli := askClient(t, catalog)
	crew := &fakeCrew{}
	r := &MCPCatalogReconciler{Client: cli, Crews: crew}
	if _, err := r.syncWithAgent(context.Background(), catalog); err != nil {
		t.Fatal(err)
	}
	if st := catalogStatus(t, cli); st.Phase != "Error" || len(crew.asked) != 0 {
		t.Errorf("status = %+v, asked = %v, want Error and no question", st, crew.asked)
	}
}
