/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
*/

package notifications

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/nats-io/nats.go"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/bus"
	"github.com/kubemoot/kubemoot/operator/pkg/crewscope"
	"github.com/kubemoot/kubemoot/operator/pkg/mesh"
)

// DispatcherDurableName is the JetStream consumer name. MUST be stable
// across operator pod restarts so the consumer's delivery position
// resumes; renaming it strands the existing consumer + loses position.
const DispatcherDurableName = "kubemoot-notification-dispatcher"

// resyncEvery is how often the dispatcher looks for crews it has no subscription for. A crew's
// stream appears when the operator has made it, so a crew that is not subscribed yet is the normal
// state of a new one, not a failure.
const resyncEvery = 15 * time.Second

// DurableSubscriber is the slice of the NATS publisher the dispatcher uses.
type DurableSubscriber interface {
	SubscribeDurable(stream, subject, durable string, handler nats.MsgHandler) (*nats.Subscription, error)
}

// CrewLister names the crews the dispatcher listens to.
type CrewLister func(ctx context.Context) ([]crewscope.Scope, error)

// Dispatcher is a leader-elected runnable that drives the
// NotificationSink -> webhook path. It holds one durable subscription on each crew's discussion
// stream, through the crew's namespace account. Sinks are looked up in the namespace the
// discussion subject names; HTTP client is injectable for tests.
type Dispatcher struct {
	Client client.Client
	// Publishers returns the subscriber of a namespace's account.
	Publishers func(namespace string) DurableSubscriber
	// Crews lists the crews to subscribe to.
	Crews         CrewLister
	HTTPClient    *http.Client
	DashboardBase string // optional, e.g. "https://dashboard.example.com"
	Now           func() time.Time
	// Resync overrides resyncEvery in tests.
	Resync time.Duration

	subs map[crewscope.Scope]*nats.Subscription
}

// NeedLeaderElection ensures only the leader pod dispatches - otherwise
// each running operator pod fires duplicate webhooks.
func (d *Dispatcher) NeedLeaderElection() bool { return true }

// Start subscribes to each crew's discussion and runs until ctx is cancelled.
// Satisfies controller-runtime's manager.Runnable.
func (d *Dispatcher) Start(ctx context.Context) error {
	log := logf.FromContext(ctx).WithName("notifications")
	if d.HTTPClient == nil {
		d.HTTPClient = &http.Client{Timeout: 10 * time.Second}
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Publishers == nil || d.Crews == nil {
		log.Info("publisher not configured - notifications dispatcher idle")
		<-ctx.Done()
		return nil
	}
	d.subs = map[crewscope.Scope]*nats.Subscription{}
	every := d.Resync
	if every <= 0 {
		every = resyncEvery
	}
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		d.sync(ctx)
		select {
		case <-ctx.Done():
			for _, sub := range d.subs {
				_ = sub.Drain()
			}
			return nil
		case <-ticker.C:
		}
	}
}

// sync subscribes to each crew that has no subscription and drops the subscription of a crew that
// is gone. A durable JetStream consumer survives operator restarts: concerns published while the
// dispatcher is offline are redelivered when it reconnects.
func (d *Dispatcher) sync(ctx context.Context) {
	log := logf.FromContext(ctx).WithName("notifications")
	crews, err := d.Crews(ctx)
	if err != nil {
		log.V(1).Info("could not list crews; keeping the subscriptions", "err", err.Error())
		return
	}
	want := map[crewscope.Scope]bool{}
	for _, scope := range crews {
		want[scope] = true
		if d.subs[scope] != nil {
			continue
		}
		sub, serr := d.subscribe(ctx, scope)
		if serr != nil {
			log.V(1).Info("dispatcher not subscribed yet; notifications wait", "namespace", scope.Namespace,
				"crew", scope.Crew, "err", serr.Error())
			continue
		}
		if sub != nil {
			d.subs[scope] = sub
		}
	}
	for scope, sub := range d.subs {
		if !want[scope] {
			_ = sub.Drain()
			delete(d.subs, scope)
		}
	}
}

func (d *Dispatcher) subscribe(ctx context.Context, scope crewscope.Scope) (*nats.Subscription, error) {
	log := logf.FromContext(ctx).WithName("notifications")
	pub := d.Publishers(scope.Namespace)
	if pub == nil {
		return nil, nil
	}
	stream := bus.DiscussStream(scope.Crew)
	return pub.SubscribeDurable(stream, mesh.Identity{Namespace: scope.Namespace, Crew: scope.Crew}.DiscussWildcard(),
		DispatcherDurableName, func(m *nats.Msg) {
			if err := d.ProcessMessage(ctx, m.Subject, m.Data); err != nil {
				log.V(1).Info("dispatch error", "subject", m.Subject, "err", err)
			}
			// Ack regardless of ProcessMessage outcome. Real failure modes:
			//   - decode error -> permanent; Nak'ing would just retry forever
			//   - k8s API error -> may be transient, but the next message in
			//     the stream will retry the same flow; redelivery storm is
			//     a worse failure than dropping one message
			//   - dispatch error -> already recorded per-sink via recordFailure;
			//     redelivery would re-dispatch to ALL sinks, double-firing
			//     the ones that already succeeded
			// AckWait+MaxDeliver in SubscribeDurable still cover the
			// "operator died mid-handler" case automatically.
			if ackErr := m.Ack(); ackErr != nil {
				log.V(1).Info("ack failed", "subject", m.Subject, "err", ackErr)
			}
		})
}

// ProcessMessage decodes, filters, routes, and dispatches one message.
// Returns nil for routine "skip" cases (wrong messageType, no matching sinks);
// returns an error only when a real failure should be visible to callers.
func (d *Dispatcher) ProcessMessage(ctx context.Context, subject string, body []byte) error {
	var msg bus.DiscussionMessage
	if err := json.Unmarshal(body, &msg); err != nil {
		return fmt.Errorf("decode: %w", err)
	}
	if msg.MessageType != ConcernMessageType {
		return nil
	}
	discussion, err := crewscope.ParseDiscussSubject(subject)
	if err != nil {
		return fmt.Errorf("could not parse namespace and crew: %w", err)
	}

	sinks := &kubemootv1alpha1.NotificationSinkList{}
	if err := d.Client.List(ctx, sinks, client.InNamespace(discussion.Namespace)); err != nil {
		return fmt.Errorf("list sinks: %w", err)
	}
	payload := BuildPayload(&msg, discussion.Scope, d.DashboardBase)
	body2, err := MarshalPayload(&payload)
	if err != nil {
		return fmt.Errorf("marshal payload: %w", err)
	}

	for i := range sinks.Items {
		sink := &sinks.Items[i]
		if !matchesFilters(sink, &msg) {
			continue
		}
		if !sink.Status.Ready {
			continue // reconciler said the spec is invalid
		}
		if err := d.dispatch(ctx, sink, body2); err != nil {
			d.recordFailure(ctx, sink, err)
			continue
		}
		d.recordSuccess(ctx, sink, msg.AgentName)
	}
	return nil
}

// matchesFilters returns true when the message should fire this sink.
// Empty filter slices mean "match anything".
func matchesFilters(sink *kubemootv1alpha1.NotificationSink, msg *bus.DiscussionMessage) bool {
	if len(sink.Spec.Channels) > 0 && !contains(sink.Spec.Channels, msg.Channel) {
		return false
	}
	if len(sink.Spec.Agents) > 0 && !contains(sink.Spec.Agents, msg.AgentName) {
		return false
	}
	return true
}

func contains(haystack []string, needle string) bool {
	for _, s := range haystack {
		if s == needle {
			return true
		}
	}
	return false
}

// dispatch performs the HTTP request. Returns a non-nil error on transport
// failure OR non-2xx response so the caller can record it on the sink status.
func (d *Dispatcher) dispatch(ctx context.Context, sink *kubemootv1alpha1.NotificationSink, body []byte) error {
	method := sink.Spec.Webhook.Method
	if method == "" {
		method = http.MethodPost
	}
	req, err := http.NewRequestWithContext(ctx, method, sink.Spec.Webhook.URL, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	title := sink.Spec.Title
	if title == "" {
		title = fmt.Sprintf("Kubemoot · %s raised a concern", agentFromBody(body))
	}
	req.Header.Set("X-Title", title)
	if sink.Spec.Priority != "" {
		req.Header.Set("X-Priority", sink.Spec.Priority)
	}
	if err := d.applyCustomHeaders(ctx, sink, req); err != nil {
		return fmt.Errorf("apply headers: %w", err)
	}

	resp, err := d.HTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("webhook returned %d", resp.StatusCode)
	}
	return nil
}

// agentFromBody re-parses the payload body to read the agent name back out
// for the default title. Cheap; payload is small.
func agentFromBody(body []byte) string {
	var p Payload
	if err := json.Unmarshal(body, &p); err != nil {
		return "agent"
	}
	if p.Agent == "" {
		return "agent"
	}
	return p.Agent
}

// applyCustomHeaders resolves Value vs ValueFrom for each header entry.
// ValueFrom currently supports secretKeyRef and configMapKeyRef (k8s
// EnvVarSource shape) but only secretKeyRef is exercised in the first
// release; configMapKeyRef is implemented since the API already accepts it.
func (d *Dispatcher) applyCustomHeaders(ctx context.Context, sink *kubemootv1alpha1.NotificationSink, req *http.Request) error {
	for _, h := range sink.Spec.Webhook.Headers {
		val, err := d.resolveHeader(ctx, sink.Namespace, &h)
		if err != nil {
			return err
		}
		req.Header.Set(h.Name, val)
	}
	return nil
}

func (d *Dispatcher) resolveHeader(ctx context.Context, namespace string, h *kubemootv1alpha1.HeaderEntry) (string, error) {
	if h.Value != "" {
		return h.Value, nil
	}
	if h.ValueFrom == nil {
		return "", errors.New("header has neither value nor valueFrom")
	}
	if ref := h.ValueFrom.SecretKeyRef; ref != nil {
		secret := &corev1.Secret{}
		if err := d.Client.Get(ctx, client.ObjectKey{Namespace: namespace, Name: ref.Name}, secret); err != nil {
			return "", fmt.Errorf("get secret %s/%s: %w", namespace, ref.Name, err)
		}
		raw, ok := secret.Data[ref.Key]
		if !ok {
			return "", fmt.Errorf("secret %s missing key %s", ref.Name, ref.Key)
		}
		return string(raw), nil
	}
	if ref := h.ValueFrom.ConfigMapKeyRef; ref != nil {
		cm := &corev1.ConfigMap{}
		if err := d.Client.Get(ctx, client.ObjectKey{Namespace: namespace, Name: ref.Name}, cm); err != nil {
			return "", fmt.Errorf("get configmap %s/%s: %w", namespace, ref.Name, err)
		}
		val, ok := cm.Data[ref.Key]
		if !ok {
			return "", fmt.Errorf("configmap %s missing key %s", ref.Name, ref.Key)
		}
		return val, nil
	}
	return "", errors.New("valueFrom must specify secretKeyRef or configMapKeyRef")
}

// now returns the current time, falling back to time.Now when no clock
// was injected. Centralizes the nil-safety so each call site doesn't
// have to.
func (d *Dispatcher) now() time.Time {
	if d.Now == nil {
		return time.Now()
	}
	return d.Now()
}

// recordSuccess increments TotalDispatched + updates lastFired fields.
// Best-effort: status update failures are logged but not returned.
func (d *Dispatcher) recordSuccess(ctx context.Context, sink *kubemootv1alpha1.NotificationSink, agent string) {
	log := logf.FromContext(ctx).WithName("notifications")
	patched := sink.DeepCopy()
	patched.Status.TotalDispatched++
	patched.Status.LastError = ""
	stamp := metav1.NewTime(d.now())
	patched.Status.LastFiredAt = &stamp
	patched.Status.LastFiredAgent = agent
	if err := d.Client.Status().Update(ctx, patched); err != nil && !apierrors.IsConflict(err) {
		log.V(1).Info("status update after success failed", "sink", sink.Name, "err", err)
	}
}

func (d *Dispatcher) recordFailure(ctx context.Context, sink *kubemootv1alpha1.NotificationSink, dispatchErr error) {
	log := logf.FromContext(ctx).WithName("notifications")
	patched := sink.DeepCopy()
	patched.Status.TotalFailed++
	patched.Status.LastError = dispatchErr.Error()
	if err := d.Client.Status().Update(ctx, patched); err != nil && !apierrors.IsConflict(err) {
		log.V(1).Info("status update after failure failed", "sink", sink.Name, "err", err)
	}
}
