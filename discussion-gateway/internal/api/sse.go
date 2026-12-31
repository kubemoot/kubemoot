package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/kubemoot/kubemoot/discussion-gateway/internal/crewscope"
	"github.com/kubemoot/kubemoot/operator/pkg/bus"
	"github.com/nats-io/nats.go/jetstream"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
)

const (
	heartbeatInterval   = 30 * time.Second
	inactiveThreshold   = 2 * time.Minute
	startTimeOffset     = 30 * time.Second
	maxBufferedMessages = 500
	// maxLookBack bounds how far back a stream reads when its request time is known;
	// the gateway forgets queued requests after the same hour.
	maxLookBack = time.Hour
)

// NATS discussion message types the gateway reads or publishes.
const (
	msgThreadStart = "thread_start"
	msgThreadClose = "thread_close"
	msgSynthesis   = "synthesis"
)

// SSE event types sent to the client.
const (
	eventError       = "error"
	eventPhase       = "phase"
	eventFinding     = "finding"
	eventThreadFound = "thread_found"
	eventDone        = "done"
)

// Agent phases: the message types that pass through as the phase status, and
// phaseDone, the status of an agent that stood aside.
const (
	phaseWaking     = "waking"
	phaseReady      = "ready"
	phaseTriaging   = "triaging"
	phaseEvaluating = "evaluating"
	phaseWaiting    = "waiting"
	phaseDone       = "done"
)

// Consensus signals an agent contributes to a discussion.
const (
	signalAgree      = "agree"
	signalBlock      = "block"
	signalFailure    = "failure"
	signalConcern    = "concern"
	signalStandAside = "stand_aside"
)

var streamLog = logf.Log.WithName("stream")

// errSubscriptionEnded means the NATS subscription stopped before the thread closed,
// for example because NATS restarted. The stream waits for NATS and continues.
var errSubscriptionEnded = errors.New("the NATS subscription ended before the thread closed")

// SSEEvent is an event sent to the client over SSE: the bus contract's stream event,
// made of its base fields, the signal metadata of a finding or stand-aside event, and
// the content of a subcommittee event, plus the SSE id.
type SSEEvent struct {
	bus.StreamEventBase
	*bus.SignalMeta
	*bus.Subcommittee
	// ID is the SSE event id, written as an "id:" field rather than in the data.
	ID string `json:"-"`
}

// sseEvent is an SSE event with base fields only.
func sseEvent(base bus.StreamEventBase) SSEEvent {
	return SSEEvent{StreamEventBase: base}
}

// streamRequest says which turn a stream follows and where in the discussion stream it
// starts reading.
type streamRequest struct {
	conversationID string
	// requestID names the request of this turn; the thread that carries it answers it.
	// Empty when unknown.
	requestID string
	// notBefore bounds where the stream starts reading, and is the earliest a thread
	// without a request ID can have started for this turn. Zero when unknown.
	notBefore time.Time
	// untimed is true when the request's ID is known and when it was queued is not.
	untimed bool
	// resume, when set, continues a stream the client already read up to a point.
	resume *resumePoint
}

// resumePoint is where a reconnecting client left off: the thread it was following and
// the last discussion-stream sequence it received. It travels as the SSE event id
// "<threadId>:<sequence>", so a standard Last-Event-ID carries it back.
type resumePoint struct {
	threadID string
	afterSeq uint64
}

// eventID is the SSE id of an event taken from the discussion stream message at seq.
func eventID(threadID string, seq uint64) string {
	if threadID == "" || seq == 0 {
		return ""
	}
	return fmt.Sprintf("%s:%d", threadID, seq)
}

// parseResumePoint reads an SSE event id written by eventID. An empty id is no resume
// point; a malformed one is an error.
func parseResumePoint(id string) (*resumePoint, error) {
	if id == "" {
		return nil, nil
	}
	i := strings.LastIndex(id, ":")
	if i <= 0 {
		return nil, fmt.Errorf("event id %q is not <threadId>:<sequence>", id)
	}
	seq, err := strconv.ParseUint(id[i+1:], 10, 64)
	if err != nil || seq == 0 {
		return nil, fmt.Errorf("event id %q has no valid sequence", id)
	}
	return &resumePoint{threadID: id[:i], afterSeq: seq}, nil
}

// resumeBound is how long a stream keeps trying to get its NATS subscription back after
// it ended before the thread closed. Reaching NATS again is what ends the wait; the bound
// only stops a stream that would otherwise wait forever.
var resumeBound = 5 * time.Minute

// pullHeartbeat is how long a stream waits for NATS to prove it is still serving the
// subscription before it counts the subscription as ended.
var pullHeartbeat = 5 * time.Second

// linkPoll is how often a stream looks at whether its NATS connection is up.
const linkPoll = 100 * time.Millisecond

// errNATSLost means the NATS connection stayed down for resumeBound. The pull iterator
// does not report this itself: once the client is reconnecting it stops watching for
// heartbeats and waits for the reconnect, so a stream following it would wait forever.
var errNATSLost = errors.New("NATS did not come back")

// The pauses between attempts to get the subscription back: the first, doubling to the cap.
const (
	resumeFirstPause = 100 * time.Millisecond
	resumeRetryMax   = 5 * time.Second
)

// ownResume drops a resume point whose thread is not one of the stream's conversation, so the
// stream starts from the conversation's own threads. The thread ID comes from the client, and
// the caller was authorized only for the conversation: a thread with no thread_start of it in
// the discussion stream is not followed.
func ownResume(
	ctx context.Context, js jetstream.JetStream, scope crewscope.Scope, req streamRequest,
) (streamRequest, error) {
	if req.resume == nil {
		return req, nil
	}
	thread := req.resume.threadID
	if threadToken(thread) {
		r := newThreadReducer(req.conversationID)
		if err := readSubject(ctx, js, scope, scope.DiscussSubject("*", thread), r.observe); err != nil {
			return req, err
		}
		if r.byID[thread] != nil {
			return req, nil
		}
	}
	req.resume = nil
	return req, nil
}

// streamDiscussion subscribes to NATS JetStream and writes SSE events to the
// provided emit function. It blocks until the thread closes, the subscription cannot be
// recovered, or ctx is cancelled. The thread is found via thread_start metadata. When
// the subscription ends before the thread closes (NATS restarted), the stream waits for
// NATS and continues after the last message it handled, so an answer published once NATS
// is back still reaches the client; the client never sees the stream end without a
// terminal event.
func streamDiscussion(
	ctx context.Context, js jetstream.JetStream, scope crewscope.Scope, req streamRequest, emit func(SSEEvent),
) error {
	cfg := consumerConfig(scope, req, time.Now())
	consumer, err := createDiscussConsumer(ctx, js, scope.DiscussStream(), cfg, emit)
	if err != nil {
		return err
	}

	emit(sseEvent(bus.StreamEventBase{Type: "connected"}))

	f := follower{
		tf: newThreadFinder(req), dedup: resumeDeduper(ctx, js, scope.DiscussStream(), req),
		activity: newActivityReporter(livenessFor(ctx, js, scope)),
		progress: &streamProgress{},
	}
	var lastSeq uint64
	stalls := 0
	for {
		err = followConsumer(ctx, js, consumer, f, emit)
		if !errors.Is(err, errSubscriptionEnded) {
			return err
		}
		stalls = nextStall(stalls, lastSeq, f.progress.seq)
		lastSeq = f.progress.seq
		streamLog.Info("The NATS subscription ended before the thread closed; waiting for NATS",
			"conversationId", req.conversationID, "threadId", f.tf.threadID, "afterSeq", lastSeq)
		if consumer, err = recoverAfterPause(ctx, js, scope.DiscussStream(), cfg, lastSeq, stalls); err != nil {
			if ctx.Err() == nil {
				emitStreamLost(emit, err)
			}
			return err
		}
	}
}

// nextStall counts the subscriptions in a row that ended without handling a message.
func nextStall(stalls int, before, after uint64) int {
	if after > before {
		return 0
	}
	return stalls + 1
}

// recoverAfterPause waits before recovering when subscriptions keep ending at once, so a
// consumer that is created and dropped again does not spin, then recovers the consumer.
func recoverAfterPause(
	ctx context.Context, js jetstream.JetStream, stream string, cfg jetstream.ConsumerConfig, afterSeq uint64, stalls int,
) (jetstream.Consumer, error) {
	if stalls > 0 {
		pause := min(resumeFirstPause<<(min(stalls, 6)-1), resumeRetryMax)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(pause):
		}
	}
	return recoverConsumer(ctx, js, stream, cfg, afterSeq)
}

// linkOutage tracks how long a connection has been down without a break.
type linkOutage struct {
	downSince time.Time
}

// lost reports whether the connection, seen as up or down at now, has been down for
// bound. Any sight of it up ends the outage.
func (o *linkOutage) lost(up bool, now time.Time, bound time.Duration) bool {
	if up {
		o.downSince = time.Time{}
		return false
	}
	if o.downSince.IsZero() {
		o.downSince = now
	}
	return now.Sub(o.downSince) >= bound
}

// watchLink returns a channel that closes once js's connection has been down for bound
// without a break. It never closes when ctx ends. The state of the connection decides;
// the bound only stops a stream that would otherwise wait for NATS forever.
func watchLink(ctx context.Context, js jetstream.JetStream, bound time.Duration) <-chan struct{} {
	lost := make(chan struct{})
	conn := js.Conn()
	if conn == nil {
		return lost
	}
	go func() {
		tick := time.NewTicker(linkPoll)
		defer tick.Stop()
		var outage linkOutage
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-tick.C:
				if outage.lost(conn.IsConnected(), now, bound) {
					close(lost)
					return
				}
			}
		}
	}()
	return lost
}

// followConsumer reads consumer's messages until the thread closes or the subscription ends.
func followConsumer(
	ctx context.Context, js jetstream.JetStream, consumer jetstream.Consumer, f follower, emit func(SSEEvent),
) error {
	iter, err := consumer.Messages(jetstream.PullHeartbeat(pullHeartbeat))
	if err != nil {
		emit(sseEvent(bus.StreamEventBase{Type: eventError, Error: fmt.Sprintf("Failed to consume: %v", err)}))
		return err
	}
	defer iter.Stop()
	watch, stopWatch := context.WithCancel(ctx)
	defer stopWatch()
	f.lost = watchLink(watch, js, resumeBound)
	err = processMessages(ctx, startMessagePump(ctx, iter, consumer.CachedInfo().Stream), f, emit)
	if errors.Is(err, errNATSLost) {
		emitStreamLost(emit, err)
	}
	return err
}

// emitStreamLost tells the client its stream ended because NATS did not come back.
func emitStreamLost(emit func(SSEEvent), cause error) {
	emit(sseEvent(bus.StreamEventBase{Type: eventError, Error: fmt.Sprintf(
		"The discussion stream was lost and did not come back: %v", cause)}))
}

// recoverConsumer creates a consumer that continues after stream sequence afterSeq (or
// starts as cfg does when no message was handled yet). It retries until NATS answers,
// the context ends, or resumeBound passes.
func recoverConsumer(
	ctx context.Context, js jetstream.JetStream, stream string, cfg jetstream.ConsumerConfig, afterSeq uint64,
) (jetstream.Consumer, error) {
	if afterSeq > 0 {
		cfg.DeliverPolicy = jetstream.DeliverByStartSequencePolicy
		cfg.OptStartSeq = afterSeq + 1
		cfg.OptStartTime = nil
	}
	deadline := time.Now().Add(resumeBound)
	pause := resumeFirstPause
	for {
		attempt, cancel := context.WithTimeout(ctx, min(resumeRetryMax, max(time.Until(deadline), resumeFirstPause)))
		consumer, err := js.CreateOrUpdateConsumer(attempt, stream, cfg)
		cancel()
		if err == nil {
			return consumer, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if time.Now().Add(pause).After(deadline) {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(pause):
		}
		pause = min(pause*2, resumeRetryMax)
	}
}

// resumeDeduper starts a stream's deduper. A resumed stream already delivered the
// message at its resume point, whose dual-published twin may come right after it, so
// that message's id counts as seen. Best effort: a message the stream no longer holds
// is simply not seeded.
func resumeDeduper(ctx context.Context, js jetstream.JetStream, streamName string, req streamRequest) *messageDeduper {
	dedup := newMessageDeduper()
	if req.resume == nil {
		return dedup
	}
	stream, err := js.Stream(ctx, streamName)
	if err != nil {
		return dedup
	}
	raw, err := stream.GetMsg(ctx, req.resume.afterSeq)
	if err != nil {
		return dedup
	}
	var last bus.DiscussionMessage
	if json.Unmarshal(raw.Data, &last) == nil {
		dedup.firstSight(last.MessageID)
	}
	return dedup
}

// consumerConfig starts a resumed stream right after the last message the client
// received. A new stream starts where this turn's threads can begin: at notBefore when
// the request time is known, else a short look-back that catches a thread_start
// published just before the stream opened.
func consumerConfig(scope crewscope.Scope, req streamRequest, now time.Time) jetstream.ConsumerConfig {
	cfg := jetstream.ConsumerConfig{
		AckPolicy:         jetstream.AckNonePolicy,
		FilterSubject:     scope.DiscussFilter(),
		InactiveThreshold: inactiveThreshold,
	}
	if req.resume != nil {
		cfg.DeliverPolicy = jetstream.DeliverByStartSequencePolicy
		cfg.OptStartSeq = req.resume.afterSeq + 1
		return cfg
	}
	start := readFrom(req, now)
	cfg.DeliverPolicy = jetstream.DeliverByStartTimePolicy
	cfg.OptStartTime = &start
	return cfg
}

// readFrom is the time a new stream starts reading the discussion stream at.
func readFrom(req streamRequest, now time.Time) time.Time {
	earliest := now.Add(-maxLookBack)
	switch {
	case req.untimed:
		return earliest
	case req.notBefore.IsZero():
		return now.Add(-startTimeOffset)
	case req.notBefore.Before(earliest):
		return earliest
	}
	return req.notBefore
}

// createDiscussConsumer verifies the NATS stream exists and creates an ephemeral
// consumer with cfg.
func createDiscussConsumer(
	ctx context.Context, js jetstream.JetStream, streamName string, cfg jetstream.ConsumerConfig, emit func(SSEEvent),
) (jetstream.Consumer, error) {
	_, err := js.Stream(ctx, streamName)
	if err != nil {
		emit(sseEvent(bus.StreamEventBase{Type: eventError, Error: "Discussion stream not available"}))
		return nil, err
	}

	consumer, err := js.CreateOrUpdateConsumer(ctx, streamName, cfg)
	if err != nil {
		emit(sseEvent(bus.StreamEventBase{Type: eventError, Error: fmt.Sprintf("Failed to create consumer: %v", err)}))
		return nil, err
	}
	return consumer, nil
}

// startMessagePump reads messages from the JetStream iterator in a goroutine
// and sends them on the returned channel. The channel is closed when the iterator
// errors or the context is cancelled. A message that did not come from stream is dropped.
func startMessagePump(ctx context.Context, iter jetstream.MessagesContext, stream string) <-chan jetstream.Msg {
	msgCh := make(chan jetstream.Msg, 64)
	go func() {
		for {
			msg, err := iter.Next()
			if err != nil {
				close(msgCh)
				return
			}
			if !fromOwnStream(msg, stream) {
				continue
			}
			select {
			case msgCh <- msg:
			case <-ctx.Done():
				close(msgCh)
				return
			}
		}
	}()
	return msgCh
}

// discussMsg is one discussion message with where and when NATS stored it.
type discussMsg struct {
	data bus.DiscussionMessage
	// crew is the crew whose subject the message was published on, "" when the subject is not a crew's.
	crew      string
	published time.Time
	seq       uint64
}

// threadFinder follows the thread that answers this turn. It buffers messages until a
// thread_start of its request arrives, then replays that thread's buffered messages. A
// thread_start with another request ID belongs to another turn and is skipped. Where
// either ID is missing (an upgrade, or a thread no request started), one published before
// notBefore is skipped. A later thread_start for the same turn supersedes the followed thread: that
// is the coordinator starting the request again, for example after it restarted, and
// the abandoned thread will never close.
type threadFinder struct {
	conversationID string
	requestID      string
	notBefore      time.Time
	threadID       string
	// matched is true once the followed thread carries the turn's request ID.
	matched bool
	buf     []discussMsg
}

func newThreadFinder(req streamRequest) *threadFinder {
	tf := &threadFinder{conversationID: req.conversationID, requestID: req.requestID, notBefore: req.notBefore}
	if req.resume != nil {
		tf.threadID = req.resume.threadID
		// The resumed thread is the turn's: one without a request ID never replaces it.
		tf.matched = req.requestID != ""
	}
	return tf
}

// process reports whether m belongs to the followed thread and should be translated.
// A thread_start that begins (or restarts) the turn's thread is announced here.
func (tf *threadFinder) process(m discussMsg, emit func(SSEEvent)) bool {
	if tf.startsThreadForTurn(m) {
		tf.follow(m, emit)
		return false
	}
	if tf.threadID == "" {
		tf.buf = append(tf.buf, m)
		if len(tf.buf) > maxBufferedMessages {
			tf.buf = tf.buf[1:]
		}
		return false
	}
	return m.data.ThreadID == tf.threadID
}

// startsThreadForTurn reports whether m is a thread_start of this turn for a thread
// other than the one followed.
func (tf *threadFinder) startsThreadForTurn(m discussMsg) bool {
	if m.data.MessageType != msgThreadStart || m.data.ThreadID == tf.threadID {
		return false
	}
	return conversationOf(m.data) == tf.conversationID && tf.answersTurn(m)
}

// follow switches to m's thread, announces it, and replays its buffered messages.
func (tf *threadFinder) follow(m discussMsg, emit func(SSEEvent)) {
	if tf.threadID != "" {
		streamLog.Info("Following a restarted thread",
			"conversationId", tf.conversationID, "abandoned", tf.threadID, "threadId", m.data.ThreadID)
	}
	tf.threadID = m.data.ThreadID
	tf.matched = tf.requestID != "" && metaString(m.data, metaRequestID) == tf.requestID
	found := bus.StreamEventBase{Type: eventThreadFound, ThreadID: tf.threadID, Timestamp: m.timestamp()}
	events := []SSEEvent{sseEvent(found)}
	collect := func(e SSEEvent) { events = append(events, e) }
	for _, b := range tf.buf {
		if b.data.ThreadID == tf.threadID {
			translateAndEmit(b.data, stamped(b, collect))
		}
	}
	tf.buf = nil
	// The replayed messages are older than the thread_start. Only the last event sent
	// here carries the thread_start's id, so a client that drops partway through has
	// its resume point before the thread_start and receives the whole set again.
	events[len(events)-1].ID = eventID(tf.threadID, m.seq)
	for _, e := range events {
		emit(e)
	}
}

// messageDeduper suppresses duplicate logical messages within a single
// discussion stream, keyed by messageId. Used because the coordinator
// dual-publishes synthesis (and possibly other messages) to overlapping
// subjects that our wildcard consumer both matches.
type messageDeduper struct {
	seen map[string]struct{}
	// limit, when positive, bounds how many ids are remembered; the set is cleared at it.
	limit int
}

// bounded limits how many ids the deduper remembers, for a stream that lives long, and
// returns it.
func (d *messageDeduper) bounded(limit int) *messageDeduper {
	d.limit = limit
	return d
}

func newMessageDeduper() *messageDeduper {
	return &messageDeduper{seen: make(map[string]struct{})}
}

// firstSight reports whether this messageId is being seen for the first time.
// An empty id (some messages omit it) is never treated as a duplicate, so it
// always returns true and the message is processed.
func (d *messageDeduper) firstSight(id string) bool {
	if id == "" {
		return true
	}
	if _, dup := d.seen[id]; dup {
		return false
	}
	if d.limit > 0 && len(d.seen) >= d.limit {
		clear(d.seen)
	}
	d.seen[id] = struct{}{}
	return true
}

// answersTurn reports whether the thread_start m is of the turn being streamed. A thread
// without a request ID never replaces a thread already matched by one.
func (tf *threadFinder) answersTurn(m discussMsg) bool {
	started := metaString(m.data, metaRequestID)
	if tf.matched && started == "" {
		return false
	}
	return answersRequest(tf.requestID, started, m.published, tf.notBefore)
}

// toDiscussMsg decodes a JetStream message, reporting false for one that is not JSON.
func toDiscussMsg(msg jetstream.Msg) (discussMsg, bool) {
	var m discussMsg
	if err := json.Unmarshal(msg.Data(), &m.data); err != nil {
		return m, false
	}
	if md, err := msg.Metadata(); err == nil && md != nil {
		m.published, m.seq = md.Timestamp, md.Sequence.Stream
	}
	return m, true
}

// follower is the state of one stream: the thread it follows, the messages it has
// seen, and who is busy on the thread.
type follower struct {
	tf       *threadFinder
	dedup    *messageDeduper
	activity *activityReporter
	progress *streamProgress
	// lost closes when NATS has been unreachable for resumeBound; nil never fires.
	lost <-chan struct{}
}

// streamProgress is the last stream sequence a stream handled, where a recovered
// subscription continues from.
type streamProgress struct {
	seq uint64
}

func (p *streamProgress) observe(seq uint64) {
	if p != nil && seq > p.seq {
		p.seq = seq
	}
}

// processMessages is the main event loop that dispatches heartbeats, activity, and
// incoming NATS messages to the SSE emitter.
// The coordinator dual-publishes some messages (notably synthesis) to both the
// broadcast subject AND the channel subject; both copies carry the same messageId and
// the wildcard filter matches both, so dedup drops the second copy.
func processMessages(ctx context.Context, msgCh <-chan jetstream.Msg, f follower, emit func(SSEEvent)) error {
	heartbeat := time.NewTicker(heartbeatInterval)
	defer heartbeat.Stop()
	activity := time.NewTicker(f.activity.interval)
	defer activity.Stop()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()

		case <-heartbeat.C:
			emit(sseEvent(bus.StreamEventBase{Type: "heartbeat"}))

		case <-activity.C:
			f.activity.report(ctx, f.tf.threadID, emit)

		case <-f.lost:
			return errNATSLost

		case msg, ok := <-msgCh:
			if !ok {
				return errSubscriptionEnded
			}
			if f.handleMessage(msg, emit) {
				return nil
			}
		}
	}
}

// handleMessage emits what one NATS message means for the followed thread, reporting
// true when it closed the thread. Every new message also updates the activity.
func (f follower) handleMessage(msg jetstream.Msg, emit func(SSEEvent)) bool {
	m, ok := toDiscussMsg(msg)
	if !ok {
		return false
	}
	f.progress.observe(m.seq)
	if !f.dedup.firstSight(m.data.MessageID) {
		return false
	}
	f.activity.observe(m)
	if !f.tf.process(m, emit) {
		return false
	}
	translate(m, emit)
	return m.data.MessageType == msgThreadClose
}

// translate emits m's SSE event, carrying its resume id and timestamp.
func translate(m discussMsg, emit func(SSEEvent)) {
	id := eventID(m.data.ThreadID, m.seq)
	translateAndEmit(m.data, stamped(m, func(e SSEEvent) {
		e.ID = id
		emit(e)
	}))
}

// translateAndEmit converts a NATS discussion message to an SSE event.
func translateAndEmit(data bus.DiscussionMessage, emit func(SSEEvent)) {
	switch data.MessageType {
	case msgThreadStart, msgReviewReady, msgAdvisory, msgHeartbeat, msgDraft:
		return
	case msgSynthesis:
		emit(sseEvent(bus.StreamEventBase{Type: msgSynthesis, Content: data.Content,
			Outcome: metaString(data, metaOutcome), NoData: metaString(data, metaNoData) == "true"}))
	case msgThreadClose:
		emit(sseEvent(doneEvent(data)))
	case msgAdvisoryReady, msgTriageResult:
		if e, ok := subcommitteeEvent(data); ok {
			emit(e)
		}
	default:
		if _, ratifies := data.Metadata[metaRatifies]; ratifies {
			return // a verdict on the draft, not a finding; the answer carries the objections that stand
		}
		if e, ok := phaseEvent(data); ok {
			emit(e)
		} else if e, ok := findingEvent(data); ok {
			emit(e)
		}
	}
}

// doneEvent is the event for a closed thread. It carries the receipt of the closing
// message, when there is one, exactly as the coordinator wrote it.
func doneEvent(data bus.DiscussionMessage) bus.StreamEventBase {
	done := bus.StreamEventBase{Type: eventDone, Outcome: metaString(data, metaOutcome)}
	if receipt, ok := data.Metadata[metaReceipt].(map[string]interface{}); ok && len(receipt) > 0 {
		done.Receipt = receipt
	}
	return done
}

// phaseEvent maps an agent's progress signals to a phase event: waking, ready,
// triaging and evaluating (with the accelerator it landed on), waiting for accelerator capacity
// (with the model it waits for), and stood aside (with the reason, when the agent
// gave one, such as accelerator-busy).
func phaseEvent(data bus.DiscussionMessage) (SSEEvent, bool) {
	e := sseEvent(bus.StreamEventBase{Type: eventPhase, Agent: data.AgentName})
	switch data.MessageType {
	case phaseWaking, phaseReady:
		e.Status = string(data.MessageType)
	case phaseTriaging, phaseEvaluating:
		e.Status, e.Accelerator = string(data.MessageType), acceleratorLabelOf(data)
		e.GPU = e.Accelerator // deprecated old name, sent for one release
	case phaseWaiting:
		e.Status, e.Model, e.Reason = phaseWaiting, metaString(data, metaModel), metaString(data, metaReason)
	case signalStandAside:
		// Carry the explicit signal alongside the done/stood-aside phase so the
		// fitness transcript can count stand-aside depth uniformly with the other
		// signals, while the dashboard still sees it as a completed phase.
		e.Status, e.StoodAside, e.Signal, e.Reason = phaseDone, true, signalStandAside, metaString(data, metaReason)
		e.SignalMeta = signalMetaOf(data)
	default:
		return SSEEvent{}, false
	}
	return e, true
}

// findingEvent maps consensus verdicts to finding events. Summary is the compact
// first line for live display; Content carries the full contribution so the
// fitness transcript keeps it as verifiable evidence. A block and a declared
// failure are first-class verdicts, persisted so fitness can measure their rates.
// SignalMeta carries the signal's metadata: model, tokens, inference time, tools,
// a spilled artifact, and what failed.
func findingEvent(data bus.DiscussionMessage) (SSEEvent, bool) {
	label := acceleratorLabelOf(data)
	e := sseEvent(bus.StreamEventBase{
		Type: eventFinding, Agent: data.AgentName, Signal: string(data.MessageType),
		Accelerator: label, GPU: label, // GPU is the deprecated old name, sent for one release
	})
	switch data.MessageType {
	case signalAgree, signalBlock, signalFailure:
		e.Summary, e.Content = extractSummary(data.Content), data.Content
	case signalConcern:
		e.Summary = data.Content
	default:
		return SSEEvent{}, false
	}
	e.SignalMeta = signalMetaOf(data)
	return e, true
}

// metaString is a metadata value as text, or empty when absent.
func metaString(data bus.DiscussionMessage, key string) string {
	if v, ok := data.Metadata[key]; ok && v != nil {
		return fmt.Sprintf("%v", v)
	}
	return ""
}

// extractSummary returns the first paragraph or first 200 chars.
func extractSummary(content string) string {
	if content == "" {
		return ""
	}
	parts := strings.SplitN(content, "\n\n", 2)
	first := strings.SplitN(parts[0], "\n", 2)[0]
	if len(first) <= 200 {
		return first
	}
	return first[:197] + "..."
}
