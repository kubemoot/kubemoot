/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package crewactivity

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/nats-io/nats.go"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/bus"
	"github.com/kubemoot/kubemoot/operator/pkg/crewscope"
	"github.com/kubemoot/kubemoot/operator/pkg/mesh"
)

// DurableName is the JetStream consumer name. It stays stable across operator restarts so the
// consumer's position resumes; renaming it strands the consumer and loses its position.
const DurableName = "kubemoot-crew-activity"

// resyncEvery is how often the tracker looks for ephemeral crews it has no subscription for. A
// crew's stream appears once the operator has made it, so a crew without one yet is a new one.
const resyncEvery = 15 * time.Second

// Subscriber is the slice of a namespace's bus connection the tracker uses.
type Subscriber interface {
	SubscribeDurableSince(stream, subject, durable string, since time.Time, handler nats.MsgHandler) (*nats.Subscription, error)
}

// Followed is an ephemeral crew to follow: its scope, and when it was formed, where a new consumer starts so
// the gap before the tracker first saw the crew is read too.
type Followed struct {
	Scope  crewscope.Scope
	Formed time.Time
}

// CrewLister names the ephemeral crews to follow.
type CrewLister func(ctx context.Context) ([]Followed, error)

// Tracker is a leader-elected runnable that follows the discussion stream of each ephemeral crew
// and records the crew's open threads, last activity and write-up on its status. Writing the status
// wakes the crew's reconcile, which decides what the state means: the tracker decides nothing.
type Tracker struct {
	Client client.Client
	// Subscribers returns the subscriber of a namespace's account.
	Subscribers func(namespace string) Subscriber
	// Crews lists the ephemeral crews to follow.
	Crews CrewLister
	// Now is the clock for a message that carries no timestamp.
	Now func() time.Time
	// Resync overrides resyncEvery in tests.
	Resync time.Duration
	// CaughtUp is told, for each crew, when its consumer has no message left to read. Nil is a tracker
	// whose crews never wait.
	CaughtUp *CaughtUp
	// pending reads the messages a subscription still has to deliver; nil asks the consumer.
	pending func(*nats.Subscription) (uint64, error)
	// pendingAfter reads how many messages follow the one just delivered; nil asks its metadata.
	pendingAfter func(*nats.Msg) (uint64, error)

	subs map[crewscope.Scope]*nats.Subscription
}

// NeedLeaderElection keeps one operator recording: two would write the same status twice.
func (t *Tracker) NeedLeaderElection() bool { return true }

// Start follows each ephemeral crew's discussion until ctx ends.
func (t *Tracker) Start(ctx context.Context) error {
	if t.Now == nil {
		t.Now = time.Now
	}
	if t.Subscribers == nil || t.Crews == nil {
		logf.FromContext(ctx).WithName("crew-activity").Info("no bus configured - the crew activity tracker is idle")
		<-ctx.Done()
		return nil
	}
	t.subs = map[crewscope.Scope]*nats.Subscription{}
	every := t.Resync
	if every <= 0 {
		every = resyncEvery
	}
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		t.sync(ctx)
		select {
		case <-ctx.Done():
			for _, sub := range t.subs {
				_ = sub.Drain()
			}
			return nil
		case <-ticker.C:
		}
	}
}

// sync subscribes to each ephemeral crew that has no subscription and drops the subscription of a
// crew that is gone. The consumer is durable: settle signals sent while the operator was down are
// delivered when it returns.
func (t *Tracker) sync(ctx context.Context) {
	log := logf.FromContext(ctx).WithName("crew-activity")
	crews, err := t.Crews(ctx)
	if err != nil {
		log.V(1).Info("could not list crews; keeping the subscriptions", "err", err.Error())
		return
	}
	want := map[crewscope.Scope]bool{}
	for _, crew := range crews {
		scope := crew.Scope
		want[scope] = true
		if t.subs[scope] != nil {
			continue
		}
		sub, serr := t.subscribe(ctx, scope, crew.Formed)
		if serr != nil {
			log.V(1).Info("not following the crew yet", "namespace", scope.Namespace, "crew", scope.Crew, "err", serr.Error())
			continue
		}
		if sub != nil {
			t.subs[scope] = sub
		}
	}
	for scope, sub := range t.subs {
		if !want[scope] {
			_ = sub.Drain()
			delete(t.subs, scope)
			t.reset(scope)
		}
	}
}

func (t *Tracker) subscribe(ctx context.Context, scope crewscope.Scope, formed time.Time) (*nats.Subscription, error) {
	sub := t.Subscribers(scope.Namespace)
	if sub == nil {
		return nil, nil
	}
	log := logf.FromContext(ctx).WithName("crew-activity")
	t.reset(scope)
	s, err := sub.SubscribeDurableSince(bus.DiscussStream(scope.Crew), mesh.Identity{Namespace: scope.Namespace, Crew: scope.Crew}.DiscussWildcard(),
		DurableName, formed, func(m *nats.Msg) {
			if err := t.Record(ctx, m.Subject, m.Data); err != nil {
				log.V(1).Info("could not record the message; the next one settles the state", "subject", m.Subject, "err", err.Error())
			}
			// Ack either way: a message that cannot be recorded now is not made better by a redelivery
			// storm, and the thread's close, which the crew's state waits on, is its own message.
			_ = m.Ack()
			if left, perr := t.messagesAfter(m); perr == nil && left == 0 {
				t.markCaughtUp(scope)
			}
		})
	if err != nil || (s == nil && t.pending == nil) { // no bus here, or a failed subscription: nothing to read
		return s, err
	}
	// A consumer with nothing to read delivers no message to say so: ask it.
	if left, perr := t.messagesBehind(s); perr == nil && left == 0 {
		t.markCaughtUp(scope)
	}
	return s, nil
}

func (t *Tracker) reset(scope crewscope.Scope) {
	if t.CaughtUp != nil {
		t.CaughtUp.Reset(scope)
	}
}

func (t *Tracker) markCaughtUp(scope crewscope.Scope) {
	if t.CaughtUp != nil {
		t.CaughtUp.Mark(scope)
	}
}

// messagesAfter is how many messages follow the one just delivered, from its JetStream metadata.
func (t *Tracker) messagesAfter(m *nats.Msg) (uint64, error) {
	if t.pendingAfter != nil {
		return t.pendingAfter(m)
	}
	md, err := m.Metadata()
	if err != nil {
		return 0, err
	}
	return md.NumPending, nil
}

// messagesBehind is how many messages a consumer has not yet delivered or has delivered and not had acked.
func (t *Tracker) messagesBehind(s *nats.Subscription) (uint64, error) {
	if t.pending != nil {
		return t.pending(s)
	}
	info, err := s.ConsumerInfo()
	if err != nil {
		return 0, err
	}
	return uint64(info.NumAckPending) + info.NumPending, nil
}

// Record folds one discussion message into the status of the crew its subject names.
func (t *Tracker) Record(ctx context.Context, subject string, data []byte) error {
	var msg bus.DiscussionMessage
	if err := json.Unmarshal(data, &msg); err != nil {
		return fmt.Errorf("decode: %w", err)
	}
	discussion, err := crewscope.ParseDiscussSubject(subject)
	if err != nil {
		return fmt.Errorf("subject: %w", err)
	}
	at := t.sentAt(&msg)
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		crew := &kubemootv1alpha1.Crew{}
		key := client.ObjectKey{Namespace: discussion.Namespace, Name: discussion.Crew}
		if err := t.Client.Get(ctx, key, crew); err != nil {
			return client.IgnoreNotFound(err)
		}
		if !crew.IsEphemeral() || !Apply(&crew.Status, &msg, at) {
			return nil
		}
		return t.Client.Status().Update(ctx, crew)
	})
}

// sentAt is when the message was sent, or now when it carries no readable time.
func (t *Tracker) sentAt(msg *bus.DiscussionMessage) time.Time {
	if at, err := time.Parse(time.RFC3339Nano, msg.Timestamp); err == nil {
		return at
	}
	return t.Now()
}
