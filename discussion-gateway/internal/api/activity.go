package api

import (
	"context"
	"encoding/json"
	"sort"
	"time"

	"github.com/kubemoot/kubemoot/operator/pkg/bus"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/kubemoot/kubemoot/discussion-gateway/internal/crewscope"
)

const (
	// eventActivity is the SSE event that reports who is busy on the followed thread.
	eventActivity = "activity"
	// activityInterval is how often an activity event is sent while someone is busy.
	activityInterval = 15 * time.Second
	// threadBeatWindow is how recent an agent's last thread message must be to count
	// as alive without its liveness heartbeat: an evaluating agent publishes a
	// discussion heartbeat every 30 seconds, so two periods plus slack.
	threadBeatWindow = 75 * time.Second
	// agentStateBucket holds each agent's liveness heartbeat, keyed <namespace>.<agent>.
	// It is the agent runtime's default bucket name (agent.heartbeat.kv-bucket).
	// fallbackBeatInterval is the heartbeat interval assumed when a heartbeat carries
	// none, and maxBeatInterval the largest one taken as plausible. The staleness rule
	// is the dashboard's (dashboard/src/lib/agent-liveness.ts).
	fallbackBeatInterval = 60
	maxBeatInterval      = 3600
	// livenessReadTimeout bounds one heartbeat read, so a slow NATS cannot hold up the
	// stream's event loop.
	livenessReadTimeout = 2 * time.Second
)

// What a busy agent is doing, as the activity event reports it.
const (
	doingWaking                = "waking"
	doingTriaging              = "triaging"
	doingEvaluating            = "evaluating"
	doingWaitingForAccelerator = "waiting_for_accelerator"
	doingReasoning             = "reasoning"
	doingWaitingForAgents      = "waiting_for_agents"
	doingSynthesizing          = "synthesizing"
)

// NATS discussion message types that change what the coordinator is doing.
const (
	msgAdvisory      = "advisory"
	msgAdvisoryReady = "advisory_ready"
	msgReviewReady   = "review_ready"
	msgDraft         = "draft"
	msgHeartbeat     = "heartbeat"
)

// Terminal signals older agents send in place of agree and stand_aside.
const (
	signalContribution = "contribution"
	signalDecline      = "decline"
)

// Discussion message metadata keys: the accelerator an agent runs on (and its deprecated old
// name, sent for one release) and the model it uses or waits for.
const (
	metaAcceleratorLabel = "acceleratorLabel"
	metaGPULabel         = "gpuLabel"
	metaModel            = "model"
	// metaRatifies marks a signal that answers a draft: the round it answers.
	metaRatifies = "ratifies"
)

// acceleratorLabelOf is the accelerator a message says its sender ran on: the current key,
// else the old one from a publisher older than this release.
func acceleratorLabelOf(m bus.DiscussionMessage) string {
	if label := metaString(m, metaAcceleratorLabel); label != "" {
		return label
	}
	return metaString(m, metaGPULabel)
}

// terminalSignals end an agent's part in a thread.
var terminalSignals = map[bus.DiscussionMessageMessageType]bool{
	signalAgree: true, signalContribution: true, signalConcern: true, signalStandAside: true,
	signalDecline: true, signalBlock: true, signalFailure: true,
}

// agentStep is the step an agent is in on a thread.
type agentStep struct {
	doing, accelerator, model string
	since                     time.Time
}

// threadActivity is what the thread's own messages say about who is working on it.
type threadActivity struct {
	coordinator string
	// advised is set once the coordinator published its advisory: its reasoning step
	// is over.
	advised bool
	// awaitingAgents is set when the coordinator woke agents and none has reported since.
	awaitingAgents bool
	synthesized    bool
	steps          map[string]agentStep
	lastSeen       map[string]time.Time
}

func newThreadActivity() *threadActivity {
	return &threadActivity{steps: map[string]agentStep{}, lastSeen: map[string]time.Time{}}
}

// activityTracker follows every thread the stream sees, so the followed thread's
// state is complete whenever the thread is found.
type activityTracker struct {
	threads map[string]*threadActivity
}

func newActivityTracker() *activityTracker {
	return &activityTracker{threads: map[string]*threadActivity{}}
}

// observe records what one discussion message says, at the time it was published.
func (a *activityTracker) observe(m bus.DiscussionMessage, at time.Time) {
	if m.ThreadID == "" {
		return
	}
	if m.MessageType == msgThreadClose {
		delete(a.threads, m.ThreadID)
		return
	}
	th, ok := a.threads[m.ThreadID]
	if !ok {
		th = newThreadActivity()
		a.threads[m.ThreadID] = th
	}
	th.observe(m, at)
}

// coordinatorUpdates are the messages that move the coordinator's own step.
var coordinatorUpdates = map[bus.DiscussionMessageMessageType]func(*threadActivity, bus.DiscussionMessage){
	msgThreadStart:   func(th *threadActivity, m bus.DiscussionMessage) { th.coordinator = m.AgentName },
	msgAdvisory:      func(th *threadActivity, _ bus.DiscussionMessage) { th.advised = true },
	msgAdvisoryReady: func(th *threadActivity, _ bus.DiscussionMessage) { th.advised, th.awaitingAgents = true, true },
	msgReviewReady:   func(th *threadActivity, _ bus.DiscussionMessage) { th.advised, th.awaitingAgents = true, true },
	// The draft is on the table: the coordinator waits for the contributors to ratify it.
	msgDraft:     func(th *threadActivity, _ bus.DiscussionMessage) { th.advised, th.awaitingAgents = true, true },
	msgSynthesis: func(th *threadActivity, _ bus.DiscussionMessage) { th.synthesized = true },
}

func (th *threadActivity) observe(m bus.DiscussionMessage, at time.Time) {
	if m.AgentName != "" {
		th.lastSeen[m.AgentName] = at
	}
	if update, ok := coordinatorUpdates[m.MessageType]; ok {
		update(th, m)
		return
	}
	if m.AgentName == "" || m.AgentName == th.coordinator {
		return
	}
	th.awaitingAgents = false
	if terminalSignals[m.MessageType] {
		delete(th.steps, m.AgentName)
		return
	}
	if step, ok := agentStepOf(m, th.steps[m.AgentName], at); ok {
		th.steps[m.AgentName] = step
	}
}

// agentStepOf is the step a progress message puts an agent in, given the step it was
// in. A discussion heartbeat keeps the current step, or means evaluating when the
// stream joined after the agent's evaluating message.
func agentStepOf(m bus.DiscussionMessage, current agentStep, at time.Time) (agentStep, bool) {
	step := agentStep{accelerator: acceleratorLabelOf(m), model: metaString(m, metaModel), since: at}
	switch m.MessageType {
	case phaseWaking, phaseReady:
		step.doing = doingWaking
	case phaseTriaging:
		step.doing = doingTriaging
	case phaseEvaluating:
		step.doing = doingEvaluating
	case phaseWaiting:
		step.doing = doingWaitingForAccelerator
	case msgHeartbeat:
		if current.doing != "" {
			return current, true
		}
		step.doing = doingEvaluating
	default:
		return agentStep{}, false
	}
	if current.doing == step.doing {
		step.since = current.since
	}
	return step, true
}

// livenessSource reports whether an agent's process is alive.
type livenessSource interface {
	alive(ctx context.Context, agent string) bool
}

// busy lists who is working on the thread now: each agent in a step that is alive,
// and the coordinator, when no agent is, with its own step. An agent counts as alive
// when its liveness heartbeat is fresh or it published on the thread within
// threadBeatWindow. Nothing is busy once the synthesis is out or the coordinator is
// gone.
func (a *activityTracker) busy(
	ctx context.Context, threadID string, now time.Time, live livenessSource,
) []bus.AgentActivity {
	th, ok := a.threads[threadID]
	if !ok || th.synthesized {
		return nil
	}
	isAlive := func(agent string) bool {
		seen, ok := th.lastSeen[agent]
		return (ok && now.Sub(seen) <= threadBeatWindow) || live.alive(ctx, agent)
	}
	var out []bus.AgentActivity
	for _, agent := range sortedKeys(th.steps) {
		if isAlive(agent) {
			out = append(out, th.steps[agent].activity(agent))
		}
	}
	if len(out) > 0 || th.coordinator == "" || !isAlive(th.coordinator) {
		return out
	}
	return []bus.AgentActivity{{Agent: th.coordinator, Doing: bus.AgentActivityDoing(th.coordinatorStep())}}
}

// coordinatorStep is what the coordinator is doing while no agent is busy: reasoning
// before its advisory, waiting for the agents it woke or that have not finished, and
// otherwise synthesizing the answer.
func (th *threadActivity) coordinatorStep() string {
	switch {
	case !th.advised:
		return doingReasoning
	case th.awaitingAgents || len(th.steps) > 0:
		return doingWaitingForAgents
	default:
		return doingSynthesizing
	}
}

func (s agentStep) activity(agent string) bus.AgentActivity {
	return bus.AgentActivity{
		Agent: agent, Doing: bus.AgentActivityDoing(s.doing), Accelerator: s.accelerator, GPU: s.accelerator, Model: s.model,
		Since: s.since.UTC().Format(time.RFC3339),
	}
}

func sortedKeys(m map[string]agentStep) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// activityEvent is the SSE event for the busy agents, or false when no one is busy.
func activityEvent(agents []bus.AgentActivity, now time.Time) (SSEEvent, bool) {
	if len(agents) == 0 {
		return SSEEvent{}, false
	}
	return sseEvent(bus.StreamEventBase{Type: eventActivity, Agents: agents, At: now.UTC().Format(time.RFC3339)}), true
}

// kvLiveness reads agents' liveness heartbeats from the kubemoot_agent_state bucket.
type kvLiveness struct {
	kv        jetstream.KeyValue
	namespace string
	now       func() time.Time
}

// alive reports whether the agent's heartbeat is fresh: no older than two of its own
// intervals, the rule the dashboard uses. A missing or unreadable heartbeat is not.
func (k kvLiveness) alive(ctx context.Context, agent string) bool {
	ctx, cancel := context.WithTimeout(ctx, livenessReadTimeout)
	defer cancel()
	entry, err := k.kv.Get(ctx, k.namespace+"."+agent)
	if err != nil {
		return false
	}
	var hb bus.AgentHeartbeat
	if json.Unmarshal(entry.Value(), &hb) != nil {
		return false
	}
	at, err := time.Parse(time.RFC3339Nano, hb.Timestamp)
	if err != nil || at.IsZero() {
		return false
	}
	return k.now().Sub(at) <= staleAfter(hb.IntervalSeconds)
}

// staleAfter is two heartbeat intervals, with the fallback for a missing or
// implausible interval.
func staleAfter(intervalSeconds int64) time.Duration {
	if intervalSeconds <= 0 || intervalSeconds > maxBeatInterval {
		intervalSeconds = fallbackBeatInterval
	}
	return 2 * time.Duration(intervalSeconds) * time.Second
}

// unknownLiveness is used when the heartbeat bucket cannot be read: every agent in a
// step counts as alive, and the coordinator's own deadlines bound how long that lasts.
type unknownLiveness struct{}

func (unknownLiveness) alive(context.Context, string) bool { return true }

// livenessFor opens the heartbeat bucket of the crew, or falls back to
// unknownLiveness when it is not there.
func livenessFor(ctx context.Context, js jetstream.JetStream, scope crewscope.Scope) livenessSource {
	kv, err := js.KeyValue(ctx, scope.StateBucket())
	if err != nil {
		streamLog.Info("Agent heartbeats unreadable; activity trusts the thread's messages",
			"bucket", scope.StateBucket(), "error", err.Error())
		return unknownLiveness{}
	}
	return kvLiveness{kv: kv, namespace: scope.Namespace, now: time.Now}
}

// activityReporter sends the followed thread's activity at a steady interval.
type activityReporter struct {
	tracker  *activityTracker
	live     livenessSource
	now      func() time.Time
	interval time.Duration
}

func newActivityReporter(live livenessSource) *activityReporter {
	return &activityReporter{tracker: newActivityTracker(), live: live, now: time.Now, interval: activityInterval}
}

// observe records m, published at the given time (zero means now).
func (r *activityReporter) observe(m discussMsg) {
	at := m.published
	if at.IsZero() {
		at = r.now()
	}
	r.tracker.observe(m.data, at)
}

// report emits an activity event for threadID when anyone is busy on it.
func (r *activityReporter) report(ctx context.Context, threadID string, emit func(SSEEvent)) {
	if threadID == "" {
		return
	}
	now := r.now()
	if e, ok := activityEvent(r.tracker.busy(ctx, threadID, now, r.live), now); ok {
		emit(e)
	}
}
