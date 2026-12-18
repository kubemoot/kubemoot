package api

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/kubemoot/kubemoot/operator/pkg/bus"
	"github.com/kubemoot/kubemoot/operator/pkg/lineage"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/kubemoot/kubemoot/discussion-gateway/internal/crewscope"
)

// peerThread is the calling thread as the caller crew's discussion stream shows it.
type peerThread struct {
	id           string
	channel      string
	conversation string
	found        bool
	closed       bool
}

// open reports whether the thread exists and has not closed.
func (t peerThread) open() bool { return t.found && !t.closed }

// readPeerThread reads one thread of the crew from its discussion stream: the thread_start names the
// conversation and the channel, and the messages after it say whether the thread has closed. The filter names
// the crew and the thread, so another crew's thread of the same id is never read.
func readPeerThread(
	ctx context.Context, js jetstream.JetStream, scope crewscope.Scope, thread string,
) (peerThread, error) {
	var t conversationThread
	out := peerThread{}
	err := readSubject(ctx, js, scope, threadFilter(scope, thread), func(m discussMsg) {
		if m.data.ThreadID != thread {
			return
		}
		if m.data.MessageType == msgThreadStart && !out.found {
			t = conversationThread{id: thread, channel: channelOf(m.data), startedAt: m.published}
			out = peerThread{id: thread, channel: t.channel, conversation: conversationOf(m.data), found: true}
			return
		}
		if out.found {
			t.apply(m)
			out.closed = t.closed
		}
	})
	return out, err
}

// threadFilter selects every channel's messages of one thread of a crew.
func threadFilter(scope crewscope.Scope, thread string) string {
	return fmt.Sprintf("kubemoot.discuss.%s.%s.*.%s", scope.Namespace, scope.Crew, thread)
}

// peerWorld is what the state of a call does in the world, through the door: its lineage store and its
// publishers.
type peerWorld struct {
	h     *Handler
	store lineage.Store
}

// save implements peerEffects.
func (w peerWorld) save(ctx context.Context, rec lineage.Record) error {
	if w.store == nil {
		return nil
	}
	return w.store.Put(ctx, rec)
}

// stopCallee implements peerEffects: the stop goes to the callee's thread as the door's own message.
func (w peerWorld) stopCallee(ctx context.Context, rec lineage.Record) error {
	scope, err := crewscope.New(w.h.namespace, rec.CalleeCrew)
	if err != nil {
		return err
	}
	thread := conversationThread{id: rec.CalleeThread, channel: rec.CalleeChannel}
	return w.h.sendControl(ctx, scope, thread, stopControl)
}

// dropQueued implements peerEffects: the call's question leaves the callee's request queue. It is gone when the
// queue held it and no coordinator had taken it; a question the queue no longer holds was taken and answered.
func (w peerWorld) dropQueued(ctx context.Context, rec lineage.Record) (bool, error) {
	scope, err := crewscope.New(w.h.namespace, rec.CalleeCrew)
	if err != nil {
		return false, err
	}
	js, err := w.h.natsClient.JetStream()
	if err != nil {
		return false, err
	}
	queue, err := readRequestQueue(ctx, js, scope)
	if err != nil {
		return false, err
	}
	var mine []pendingQuestion
	for _, q := range queue {
		if q.req.RequestID == rec.RequestID {
			mine = append(mine, q)
		}
	}
	if len(mine) == 0 {
		return false, nil
	}
	cancelled, _, err := cancelQueued(ctx, js, scope, mine)
	return err == nil && cancelled == len(mine), err
}

// answerCaller implements peerEffects: a peer_answer in the caller's thread, from the door, saying what
// became of the call and nothing a caller can forge.
func (w peerWorld) answerCaller(ctx context.Context, rec lineage.Record, outcome, content string) error {
	scope, err := crewscope.New(w.h.namespace, rec.CallerCrew)
	if err != nil {
		return err
	}
	meta := bus.DiscussionMessageMetadata{
		metaPeerCrew: rec.CalleeCrew, metaPeerOutcome: outcome, metaRequestID: rec.RequestID,
	}
	if rec.CalleeThread != "" {
		meta[metaPeerThreadID] = rec.CalleeThread
	}
	msg := bus.DiscussionMessage{
		MessageID: uuid.New().String(), ThreadID: rec.CallerThread, AgentName: agentNameGateway,
		MessageType: msgPeerAnswer, Content: content, Channel: rec.CallerChannel, Metadata: meta,
		Timestamp: time.Now().UTC().Format(time.RFC3339),
	}
	data, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	return w.h.natsClient.Publish(ctx, scope.DiscussSubject(rec.CallerChannel, rec.CallerThread), data)
}

// followPeerCall follows the two threads of a call until it needs nothing more of the door, and returns the
// function that stops following. The call is followed from now on, or, for a call a restarted door takes up
// again, from the beginning of both threads. The followers live as long as the call, which lives as long as the
// caller's thread, and end at once when the door shuts down.
func (h *Handler) followPeerCall(
	ctx context.Context, js jetstream.JetStream, call *peerCall, replay bool,
) (func(), error) {
	callee, err := crewscope.New(h.namespace, call.rec.CalleeCrew)
	if err != nil {
		return nil, err
	}
	caller, err := crewscope.New(h.namespace, call.rec.CallerCrew)
	if err != nil {
		return nil, err
	}
	run := context.WithoutCancel(ctx)
	run, cancel := context.WithCancel(run)
	stopOnShutdown := context.AfterFunc(h.streamsEnd, cancel)
	stops := []func(){cancel, func() { stopOnShutdown() }}
	cleanup := func() {
		for _, stop := range stops {
			stop()
		}
	}
	for _, f := range []peerFollower{
		{scope: callee, filter: callee.DiscussFilter(), on: call.onCallee},
		{scope: caller, filter: threadFilter(caller, call.rec.CallerThread), on: call.onCaller},
	} {
		stop, err := f.start(run, js, replay)
		if err != nil {
			cleanup()
			return nil, err
		}
		stops = append(stops, stop)
	}
	if err := h.watchCallee(run, call); err != nil {
		cleanup()
		return nil, err
	}
	go func() {
		select {
		case <-call.Done():
		case <-run.Done():
		}
		cleanup()
	}()
	return cleanup, nil
}

// watchCallee ends the call as unavailable when its callee crew stops being served or ready before it began
// a thread, so a caller held for the answer is released by the state of the crew and not by a time. It reads
// the crew once the watch begins and again at each change, and stops with the call. A directory that cannot
// say when a crew changes (one that is not a CrewWatcher) leaves the call to the callee's own messages.
func (h *Handler) watchCallee(run context.Context, call *peerCall) error {
	watcher, ok := h.crews.(CrewWatcher)
	if !ok {
		return nil
	}
	changes, err := watcher.Changes(run)
	if err != nil {
		return err
	}
	go func() {
		for {
			select {
			case <-call.Done():
				return
			case _, open := <-changes:
				if !open {
					return
				}
			}
			if refusal := h.calleeAvailable(run, call.rec.CalleeCrew); refusal != nil &&
				refusal.outcome == bus.PeerAskResponseOutcomeUnavailable {
				call.onCalleeUnavailable(run, refusal.reason)
			}
		}
	}()
	return nil
}

// peerFollower is one consumer of a crew's discussion stream that feeds a call.
type peerFollower struct {
	scope  crewscope.Scope
	filter string
	on     func(context.Context, discussMsg)
}

// start creates the consumer and delivers each message of the crew's own stream to the call.
func (f peerFollower) start(ctx context.Context, js jetstream.JetStream, replay bool) (func(), error) {
	policy := jetstream.DeliverNewPolicy
	if replay {
		policy = jetstream.DeliverAllPolicy
	}
	consumer, err := js.CreateConsumer(ctx, f.scope.DiscussStream(), jetstream.ConsumerConfig{
		AckPolicy: jetstream.AckNonePolicy, DeliverPolicy: policy, FilterSubject: f.filter,
		InactiveThreshold: inactiveThreshold,
	})
	if err != nil {
		return nil, err
	}
	stream := f.scope.DiscussStream()
	consuming, err := consumer.Consume(func(msg jetstream.Msg) {
		m, ok := toDiscussMsg(msg)
		if ok && fromOwnStream(msg, stream) {
			f.on(ctx, m)
		}
	})
	if err != nil {
		deleteConsumer(ctx, js, stream, consumer.CachedInfo().Name)
		return nil, err
	}
	return func() {
		consuming.Stop()
		deleteConsumer(ctx, js, stream, consumer.CachedInfo().Name)
	}, nil
}

// ResumePeerCalls takes up again every call the door recorded and that has not ended, after a restart: the
// state of a call is its record and the two threads, so the followers are made again from them. It returns how many
// it took up. A call whose threads cannot be followed is logged and left, and the next restart tries again.
func (h *Handler) ResumePeerCalls(ctx context.Context) (int, error) {
	if h.peers == nil || !h.natsClient.IsConfigured() {
		return 0, nil
	}
	js, err := h.natsClient.JetStream()
	if err != nil {
		return 0, err
	}
	kv, err := js.KeyValue(ctx, bus.ConversationOwnersBucket)
	if err != nil {
		return 0, err
	}
	records, err := lineage.KV{Bucket: kv}.All(ctx)
	if err != nil {
		return 0, err
	}
	taken := 0
	for _, rec := range records {
		if rec.Done() {
			continue
		}
		call := newPeerCall(rec, peerWorld{h: h, store: lineage.KV{Bucket: kv}})
		call.resume(ctx)
		if _, err := h.followPeerCall(ctx, js, call, true); err != nil {
			handlerLog.Error(err, "Could not take up a peer call again", "callee", rec.CalleeCrew)
			continue
		}
		taken++
	}
	return taken, nil
}
