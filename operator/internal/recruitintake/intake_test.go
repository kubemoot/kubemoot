/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package recruitintake

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/crewscope"
)

const (
	testNS    = "team"
	testCrew  = "alpha"
	validBody = `{"requestId":"req-00000001","threadId":"t1","conversationId":"c1","scope":"agent","templates":["reviewer"],"purpose":"a second look","requesterHash":"` +
		"0000000000000000000000000000000000000000000000000000000000000000" + `"}`
)

func newIntake(t *testing.T, objs ...runtime.Object) (*Intake, crewscope.Scope) {
	t.Helper()
	s := runtime.NewScheme()
	if err := kubemootv1alpha1.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	b := fake.NewClientBuilder().WithScheme(s).WithRuntimeObjects(objs...)
	scope, err := crewscope.New(testNS, testCrew)
	if err != nil {
		t.Fatal(err)
	}
	return &Intake{Client: b.Build()}, scope
}

func crewObject() *kubemootv1alpha1.Crew {
	return &kubemootv1alpha1.Crew{ObjectMeta: metav1.ObjectMeta{Name: testCrew, Namespace: testNS, UID: "crew-uid"}}
}

func get(t *testing.T, i *Intake, name string) (*kubemootv1alpha1.Recruitment, error) {
	t.Helper()
	rec := &kubemootv1alpha1.Recruitment{}
	err := i.Client.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: name}, rec)
	return rec, err
}

func TestRecordMakesTheRecruitmentOwnedByTheCrewThatAskedAndTwiceMakesOne(t *testing.T) {
	i, scope := newIntake(t, crewObject())
	for n := 0; n < 2; n++ {
		if err := i.Record(context.Background(), scope, []byte(validBody)); err != nil {
			t.Fatalf("record %d: %v", n, err)
		}
	}
	rec, err := get(t, i, NameOf(testCrew, "req-00000001"))
	if err != nil {
		t.Fatal(err)
	}
	if rec.Spec.Crew != testCrew || rec.Spec.Scope != kubemootv1alpha1.RecruitScopeAgent || rec.Spec.ConversationID != "c1" ||
		rec.Spec.Memory != kubemootv1alpha1.RecruitmentMemoryMoot || len(rec.OwnerReferences) != 1 || rec.OwnerReferences[0].Name != testCrew {
		t.Errorf("recruitment %+v owners %v", rec.Spec, rec.OwnerReferences)
	}
}

// The crew is the one the stream belongs to: a body cannot name another.
func TestRecordTakesTheCrewFromTheStreamNotTheBody(t *testing.T) {
	i, scope := newIntake(t, crewObject())
	body := `{"requestId":"req-00000002","crew":"other","threadId":"t1","scope":"agent","templates":["r"],"purpose":"p","requesterHash":"` +
		"0000000000000000000000000000000000000000000000000000000000000000" + `"}`
	if err := i.Record(context.Background(), scope, []byte(body)); err != nil {
		t.Fatal(err)
	}
	if rec, err := get(t, i, NameOf(testCrew, "req-00000002")); err != nil || rec.Spec.Crew != testCrew {
		t.Errorf("crew %q err %v", rec.Spec.Crew, err)
	}
}

func TestRecordDropsWhatCannotBeReadAndKeepsWhatCanBeRetried(t *testing.T) {
	i, scope := newIntake(t, crewObject())
	if err := i.Record(context.Background(), scope, []byte("{not json")); !errors.Is(err, errUnreadable) {
		t.Errorf("garbage: %v, want unreadable", err)
	}
	gone, goneScope := newIntake(t)
	if err := gone.Record(context.Background(), goneScope, []byte(validBody)); !errors.Is(err, errUnreadable) {
		t.Errorf("a crew that is gone: %v, want unreadable", err)
	}
}

func TestReconcilerFollowsTheCrewsRecruitStreamAndLetsGoOfADeletedCrew(t *testing.T) {
	var gotStream, gotSubject, gotDurable string
	calls := 0
	sub := subscriberFunc(func(stream, subject, durable string) (*nats.Subscription, error) {
		calls++
		gotStream, gotSubject, gotDurable = stream, subject, durable
		return nil, nil
	})
	i, _ := newIntake(t, crewObject())
	i.Subscribers = func(string) Subscriber { return sub }
	r := &Reconciler{Client: i.Client, Intake: i}
	req := ctrl.Request{NamespacedName: types.NamespacedName{Namespace: testNS, Name: testCrew}}
	if _, err := r.Reconcile(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if calls != 1 || gotStream != "KUBEMOOT_RECRUIT_alpha" || gotSubject != "kubemoot.recruit.team.alpha.q" || gotDurable != "recruit-team-alpha" {
		t.Errorf("calls %d stream %q subject %q durable %q", calls, gotStream, gotSubject, gotDurable)
	}
	gone := &Reconciler{Client: fake.NewClientBuilder().WithScheme(i.Client.Scheme()).Build(), Intake: i}
	if _, err := gone.Reconcile(context.Background(), req); err != nil {
		t.Errorf("a deleted crew: %v", err)
	}
}

func TestReconcilerIgnoresANameThatIsNoSubjectToken(t *testing.T) {
	i, _ := newIntake(t)
	r := &Reconciler{Client: i.Client, Intake: i}
	if _, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: types.NamespacedName{Namespace: testNS, Name: "a.b"}}); err != nil {
		t.Errorf("a name with a dot: %v", err)
	}
}

type subscriberFunc func(stream, subject, durable string) (*nats.Subscription, error)

func (f subscriberFunc) SubscribeDurable(stream, subject, durable string, _ nats.MsgHandler) (*nats.Subscription, error) {
	return f(stream, subject, durable)
}

// A delivery outlives the reconcile that followed the stream: the manager's context is used once Start gave it,
// and before that the reconcile's cancellation is cut away.
func TestADeliveryRunsInTheManagersContextNotTheReconcilesOne(t *testing.T) {
	i, _ := newIntake(t)
	reconcile, cancelReconcile := context.WithCancel(context.Background())
	cancelReconcile()
	if got := i.followContext(reconcile); got.Err() != nil {
		t.Errorf("before Start the delivery context is cancelled: %v", got.Err())
	}
	manager, stop := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- i.Start(manager) }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		i.mu.Lock()
		set := i.base != nil
		i.mu.Unlock()
		if set || time.Now().After(deadline) {
			break
		}
		time.Sleep(time.Millisecond)
	}
	i.mu.Lock()
	got := i.followContext(reconcile)
	i.mu.Unlock()
	if got.Err() != nil {
		t.Errorf("the manager's context is cancelled early: %v", got.Err())
	}
	stop()
	if err := <-done; err != nil {
		t.Errorf("Start: %v", err)
	}
	if got.Err() == nil {
		t.Error("the delivery context does not end with the manager's")
	}
}
