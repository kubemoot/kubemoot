/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

// Package recruitintake takes each crew's requests for help from the crew's recruit stream and records each as a
// Recruitment. It decides nothing: the Recruitment controller admits, seats or forms. A request holds ids, a purpose
// sentence and a digest, never the question, the brief or the person.
package recruitintake

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"github.com/nats-io/nats.go"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/bus"
	"github.com/kubemoot/kubemoot/operator/pkg/crewscope"
	"github.com/kubemoot/kubemoot/operator/pkg/mesh"
)

// Subscriber is the slice of a namespace's bus connection the intake uses.
type Subscriber interface {
	SubscribeDurable(stream, subject, durable string, handler nats.MsgHandler) (*nats.Subscription, error)
}

// errUnreadable marks a message no retry can fix: it is acknowledged and dropped.
var errUnreadable = errors.New("unreadable recruit request")

// unreadableFormat joins errUnreadable and what made the request unreadable.
const unreadableFormat = "%w: %v"

// Intake follows the recruit stream of each crew the Crew reconciler names.
type Intake struct {
	Client client.Client
	// Subscribers returns the subscriber of a namespace's account; nil or a nil result means no bus here.
	Subscribers func(namespace string) Subscriber

	mu   sync.Mutex
	subs map[crewscope.Scope]*nats.Subscription
	// base is the manager's context, set by Start. A request is taken for as long as the operator runs, not for
	// as long as the reconcile that followed the stream.
	base context.Context
}

// Start gives the intake the manager's context and holds it until the manager stops, so it implements
// manager.Runnable. A subscription taken before Start uses a context cut loose from its reconcile.
func (i *Intake) Start(ctx context.Context) error {
	i.mu.Lock()
	i.base = ctx
	i.mu.Unlock()
	<-ctx.Done()
	return nil
}

// followContext is the context a delivery runs in: the manager's once it is set, else the caller's values with
// the caller's cancellation removed. The caller holds the lock.
func (i *Intake) followContext(ctx context.Context) context.Context {
	if i.base != nil {
		return i.base
	}
	return context.WithoutCancel(ctx)
}

// Follow subscribes to the crew's recruit stream if it is not followed yet. The consumer is durable, so a request
// published while the operator was down is taken when it returns.
func (i *Intake) Follow(ctx context.Context, scope crewscope.Scope) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.subs == nil {
		i.subs = map[crewscope.Scope]*nats.Subscription{}
	}
	if sub := i.subs[scope]; sub != nil && sub.IsValid() {
		return nil
	}
	if i.Subscribers == nil {
		return nil
	}
	sub := i.Subscribers(scope.Namespace)
	if sub == nil {
		return nil
	}
	id := mesh.Identity{Namespace: scope.Namespace, Crew: scope.Crew}
	deliverCtx := i.followContext(ctx)
	s, err := sub.SubscribeDurable(bus.RecruitStream(scope.Crew), id.RecruitSubject(), id.RecruitConsumer(),
		func(m *nats.Msg) { i.deliver(deliverCtx, scope, m) })
	if err != nil {
		return fmt.Errorf("following the recruit stream of crew %s/%s: %w", scope.Namespace, scope.Crew, err)
	}
	if s != nil {
		i.subs[scope] = s
	}
	return nil
}

// Forget drops the subscription of a crew that is gone.
func (i *Intake) Forget(scope crewscope.Scope) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if sub := i.subs[scope]; sub != nil {
		_ = sub.Drain()
	}
	delete(i.subs, scope)
}

// deliver records one message: acknowledged when recorded or unreadable, redelivered when it could not be recorded now.
func (i *Intake) deliver(ctx context.Context, scope crewscope.Scope, m *nats.Msg) {
	err := i.Record(ctx, scope, m.Data)
	if err != nil && !errors.Is(err, errUnreadable) {
		logf.FromContext(ctx).WithName("recruit-intake").V(1).Info("could not record the request; it is redelivered",
			"crew", scope.Crew, "err", err.Error())
		_ = m.Nak()
		return
	}
	if err != nil {
		logf.FromContext(ctx).WithName("recruit-intake").Info("dropped a request that cannot be read", "crew", scope.Crew, "err", err.Error())
	}
	_ = m.Ack()
}

// request is the body of recruit-request.json.
type request struct {
	RequestID      string   `json:"requestId"`
	ThreadID       string   `json:"threadId"`
	ConversationID string   `json:"conversationId"`
	Scope          string   `json:"scope"`
	Templates      []string `json:"templates"`
	Definition     string   `json:"definition"`
	Purpose        string   `json:"purpose"`
	RequesterHash  string   `json:"requesterHash"`
	Memory         string   `json:"memory"`
}

// Record makes the Recruitment of one request, owned by the crew that asked. The crew is the one the stream names,
// never one the body names, and the name is a function of the crew and the request id, so a request delivered twice
// is one record.
func (i *Intake) Record(ctx context.Context, scope crewscope.Scope, data []byte) error {
	var req request
	if err := json.Unmarshal(data, &req); err != nil {
		return fmt.Errorf(unreadableFormat, errUnreadable, err)
	}
	crew := &kubemootv1alpha1.Crew{}
	if err := i.Client.Get(ctx, client.ObjectKey{Namespace: scope.Namespace, Name: scope.Crew}, crew); err != nil {
		if apierrors.IsNotFound(err) {
			return fmt.Errorf("%w: crew %s is gone", errUnreadable, scope.Crew)
		}
		return err
	}
	rec := recruitmentOf(scope, &req)
	if err := controllerutil.SetOwnerReference(crew, rec, i.Client.Scheme()); err != nil {
		return fmt.Errorf(unreadableFormat, errUnreadable, err)
	}
	if err := i.Client.Create(ctx, rec); err != nil {
		switch {
		case apierrors.IsAlreadyExists(err):
			return nil
		case apierrors.IsInvalid(err):
			return fmt.Errorf(unreadableFormat, errUnreadable, err)
		}
		return err
	}
	return nil
}

// recruitmentOf is the record of a request. The spec's own validation (patterns, lengths, which fields go with
// which scope) refuses what the contract does not allow.
func recruitmentOf(scope crewscope.Scope, req *request) *kubemootv1alpha1.Recruitment {
	spec := kubemootv1alpha1.RecruitmentSpec{
		RequestID: req.RequestID, ThreadID: req.ThreadID, ConversationID: req.ConversationID, Crew: scope.Crew,
		Scope: kubemootv1alpha1.RecruitScope(req.Scope), Templates: req.Templates, Definition: req.Definition,
		Purpose: req.Purpose, RequesterHash: req.RequesterHash, Memory: kubemootv1alpha1.RecruitmentMemory(req.Memory),
	}
	if spec.Memory == "" {
		spec.Memory = kubemootv1alpha1.RecruitmentMemoryMoot
	}
	return &kubemootv1alpha1.Recruitment{
		ObjectMeta: metav1.ObjectMeta{Name: NameOf(scope.Crew, req.RequestID), Namespace: scope.Namespace},
		Spec:       spec,
	}
}

// NameOf is the name of the Recruitment of a crew's request.
func NameOf(crew, requestID string) string { return bus.RecruitmentName(crew, requestID) }
