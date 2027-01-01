package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.logging.LogContent;
import ai.kubemoot.agent.nats.CoordinatorEventLog.AppendResult;
import ai.kubemoot.agent.nats.DiscussionOrchestrator.ThreadState;
import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import com.fasterxml.jackson.databind.node.ArrayNode;
import com.fasterxml.jackson.databind.node.MissingNode;
import com.fasterxml.jackson.databind.node.ObjectNode;
import org.eclipse.microprofile.config.ConfigProvider;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

import java.time.Instant;
import java.util.Collection;
import java.util.List;
import java.util.Set;
import java.util.TreeMap;
import java.util.TreeSet;
import java.util.function.BiFunction;
import java.util.function.BooleanSupplier;
import java.util.function.Supplier;

import static ai.kubemoot.agent.nats.CoordinatorEvent.*;
import static ai.kubemoot.agent.nats.CoordinatorWire.*;

/**
 * Writes the coordinator's decisions to the thread's log. The orchestrator calls one
 * method here after each decision, passing the thread; the recorder reads the thread's
 * state after the decision and writes what the decision changed, so the orchestrator
 * holds no event-building code. With the event log off every method returns at once.
 *
 * <p>Each method returns whether the coordinator may carry out what the decision
 * leads to. While the log is up that is the write-ahead rule: a decision's effect (a
 * brief, a phase signal, the answer) is published only after its event is appended.
 * When an append fails the log is down for that thread: the effect is published anyway,
 * the thread is marked unlogged (not resumable, since its log is incomplete), and no
 * further event is appended to it. The only false is a fence.
 *
 * <p>Every append states the last sequence this writer saw on the thread's subject. When
 * the log refuses it because another writer appended in between, the thread is fenced:
 * this coordinator no longer owns it, every later method returns false for it, and the
 * orchestrator stops acting on it ({@link #fenced}).
 *
 * <p>A bug while building an event is treated as a failed append and never stops a discussion.
 * The events of one thread are built and appended one at a time, in order.
 */
final class CoordinatorEventRecorder {

    private static final String FIELD_METADATA = "metadata";
    private static final String FIELD_TOKENS = "tokens";

    /** The setting that turns the log on: environment variable {@code KUBEMOOT_COORDINATOR_EVENT_LOG}. */
    static final String CONFIG_KEY = "kubemoot.coordinator.event-log";

    private static final Logger log = LoggerFactory.getLogger(CoordinatorEventRecorder.class);
    private static final String MESSAGE_SUFFIX = "/msg/";

    /** True when {@code messageId} was made from a logged event (see {@link #messageId}) rather than chosen at random. */
    static boolean isDerivedId(String messageId) {
        return messageId != null && messageId.contains(MESSAGE_SUFFIX);
    }

    private final boolean enabled;
    private final CoordinatorEventLog eventLog;
    private final BiFunction<String, String, String> subjectFor;
    private final String coordinator;
    private final ObjectMapper mapper;
    private final Supplier<Instant> clock;
    private final DiscussionMetrics metrics;

    CoordinatorEventRecorder(boolean enabled, CoordinatorEventLog eventLog,
                             BiFunction<String, String, String> subjectFor, String coordinator,
                             ObjectMapper mapper, Supplier<Instant> clock, DiscussionMetrics metrics) {
        this.enabled = enabled;
        this.eventLog = eventLog;
        this.subjectFor = subjectFor;
        this.coordinator = coordinator;
        this.mapper = mapper;
        this.clock = clock;
        this.metrics = metrics;
    }

    /** A recorder that writes nothing. */
    static CoordinatorEventRecorder off() {
        return new CoordinatorEventRecorder(false, CoordinatorEventLog.OFF, (crew, id) -> id, "", new ObjectMapper(),
                Instant::now, null);
    }

    /** The recorder for this runtime: on only when {@link #CONFIG_KEY} is true. */
    static CoordinatorEventRecorder fromConfig(String coordinator, NatsConnectionProvider natsProvider,
                                               ObjectMapper mapper, DiscussionMetrics metrics) {
        boolean on = ConfigProvider.getConfig().getOptionalValue(CONFIG_KEY, Boolean.class).orElse(false);
        if (!on) {
            return off();
        }
        log.info("Coordinator event log is on: decisions are written to the crew's coordinator stream (KUBEMOOT_COORDINATOR_<crew>)");
        return new CoordinatorEventRecorder(true, new NatsCoordinatorEventLog(natsProvider, mapper),
                (crew, threadId) -> natsProvider.scope().forCrew(crew).coordinatorSubject(threadId),
                coordinator, mapper, Instant::now, metrics);
    }

    boolean enabled() {
        return enabled;
    }

    /** True once another coordinator's append showed this one no longer owns the thread. */
    boolean fenced(ThreadState s) {
        return s != null && s.trace.fenced();
    }

    /** True once an append failed for the thread: its log is incomplete and it is not resumable. */
    boolean unlogged(ThreadState s) {
        return s != null && s.trace.unlogged();
    }

    /**
     * The id of the bus message {@code messageType} that carries out the decision last
     * written as an event of {@code eventType}, or null when the log is not recording the
     * thread (the message then gets a random id). The same decision made twice has the
     * same id, so a repeat is dropped by the stream and by every consumer.
     */
    String messageId(ThreadState s, String eventType, String messageType) {
        String eventId = enabled && s != null ? s.trace.lastEventId(eventType) : null;
        boolean thisRound = eventId != null && !s.trace.unlogged()
                && eventId.startsWith(s.threadId + "/" + s.trace.round() + "/");
        return thisRound ? eventId + MESSAGE_SUFFIX + messageType : null;
    }

    /** The id of the {@code thread_close} message: derived from the id of the thread's close event. */
    String closeMessageId(ThreadState s) {
        boolean logged = enabled && s != null && s.trace.opened() && !s.trace.unlogged();
        return logged ? keyed(s, "closed") + MESSAGE_SUFFIX + DiscussionOrchestrator.MSG_THREAD_CLOSE : null;
    }

    // --- decisions, in the order a thread meets them ---

    /** The thread exists: started by a request this coordinator took, or by an external {@code thread_start}. */
    boolean opened(ThreadState s, String source) {
        // A thread is opened once; one taken over from an earlier run already is.
        if (!enabled || s.trace.opened()) {
            return true;
        }
        s.trace.markOpened();
        return write(s, () -> {
            ObjectNode d = mapper.createObjectNode();
            putText(d, "crew", s.crew);
            putText(d, "conversationId", s.conversationId);
            putText(d, "userQuery", s.userQuery);
            putText(d, "primaryChannel", s.primaryChannel);
            d.put("source", source);
            d.put("openedAt", s.threadCreated.toString());
            d.put(PHASE_STARTED_AT, s.phaseStarted.toString());
            if (s.requestSeq > 0) {
                d.put("requestSeq", s.requestSeq);
            }
            return emit(s, THREAD_OPENED, s.threadId + "/opened", d);
        });
    }

    /**
     * This coordinator took the thread over after the one that wrote its log stopped.
     * {@code fromSeq} is the last event it read. The thread's clocks count from now.
     */
    boolean resumed(ThreadState s, long fromSeq) {
        return write(s, () -> {
            ObjectNode d = mapper.createObjectNode();
            d.put("fromSeq", fromSeq);
            d.put("resumedAt", s.threadCreated.toString());
            return emit(s, COORDINATOR_RESUMED, keyed(s, "resumed/" + s.trace.enter(COORDINATOR_RESUMED)), d);
        });
    }

    /** The id of the {@code thread_start} message of a thread this coordinator opened, or null when its log is not recording. */
    String openMessageId(ThreadState s) {
        boolean logged = enabled && s != null && s.trace.opened() && !s.trace.unlogged();
        return logged ? s.threadId + "/opened" + MESSAGE_SUFFIX + "thread_start" : null;
    }

    /** Takes up a thread another run wrote: its events as read, and the sequence of the last one. */
    void adopt(ThreadState s, List<CoordinatorEvent> read, long lastSequence) {
        s.trace.restore(read, lastSequence);
    }

    /** The thread moved to its current phase (anything but closed, which has its own event). */
    boolean phaseEntered(ThreadState s, String reason) {
        return write(s, () -> {
            ObjectNode d = mapper.createObjectNode();
            d.put(PHASE, s.phase.name());
            d.put(PHASE_STARTED_AT, s.phaseStarted.toString());
            putText(d, "phaseBeforePause", s.phaseBeforePause == null ? null : s.phaseBeforePause.name());
            d.put(ADVISORY_PENDING, s.advisoryPending.get());
            d.put(REASON, reason);
            return emit(s, PHASE_ENTERED, keyed(s, "phase/" + s.phase.name() + "/" + s.trace.enter(s.phase.name())), d);
        });
    }

    /** The advisory step chose who to convene, by reasoning, by a fallback, or not at all (everyone may take part). */
    boolean subcommitteeConvened(ThreadState s, DiscussionOrchestrator.ReasoningResult reasoning,
                                 DiscussionOrchestrator.AdvisoryOutcome outcome) {
        return write(s, () -> {
            boolean byReasoning = reasoning != null && !reasoning.selected().isEmpty();
            return subcommittee(s, byReasoning ? "reasoning" : fallbackPath(s), outcome.wisdom(), outcome.technologies(),
                    byReasoning);
        });
    }

    /** The advisory step failed: no subcommittee was chosen and every agent may take part. */
    boolean advisoryFailed(ThreadState s) {
        return write(s, () -> subcommittee(s, "broadcast", null, List.of(), false));
    }

    /** The coordinator chose no toolers and answered from its own reasoning. */
    boolean answeredDirectly(ThreadState s, DiscussionOrchestrator.ReasoningResult reasoning) {
        return write(s, () -> subcommittee(s, "direct", reasoning.answer(), reasoning.technologies(), false));
    }

    /** The advisory step ended and the evaluation clock reset: signals cleared, roster set. */
    boolean evaluationStarted(ThreadState s) {
        return write(s, () -> {
            ObjectNode d = mapper.createObjectNode();
            d.set(ROSTER, strings(s.phaseRoster.get().members()));
            d.put(STARTED_AT, s.phaseStarted.toString());
            return emit(s, EVALUATION_STARTED, keyed(s, "evaluation/" + s.trace.enter(EVALUATION_STARTED)), d);
        });
    }

    /** Review began: the analysts it woke, each pending with a deadline. */
    boolean reviewStarted(ThreadState s) {
        return write(s, () -> {
            ObjectNode d = mapper.createObjectNode();
            d.set(ROSTER, strings(s.phaseRoster.get().members()));
            ObjectNode pending = d.putObject(PENDING);
            new TreeMap<>(s.pendingEvaluations).forEach(pending::put);
            return emit(s, REVIEW_STARTED, keyed(s, "review/" + s.trace.enter(REVIEW_STARTED)), d);
        });
    }

    /**
     * An agent's signal was applied to the thread. Records the signals that change state
     * (not a heartbeat, which only refreshes a deadline); a failure is its own event.
     */
    boolean signalApplied(ThreadState s, String agent, String messageType, JsonNode message) {
        return write(s, () -> {
            JsonNode msg = message == null ? MissingNode.getInstance() : message;
            if (FAILURE.equals(messageType)) {
                return failure(s, agent, msg, false);
            }
            String signal = signalFor(messageType);
            return signal == null || signal(s, agent, signal, msg);
        });
    }

    /**
     * An agent asked a clarifying question. Relayed ({@code refusal} null): the agent asked is
     * pending until {@code deadlineAt}. Refused: {@code refusal} and its reason say why, and the
     * question is the asker's concern, which ends its turn.
     */
    boolean questionAsked(ThreadState s, RecheckState.Question q, RecheckState.Refusal refusal, long deadlineAt) {
        return write(s, () -> {
            ObjectNode d = question(q);
            d.put("relayed", refusal == null);
            if (refusal == null) {
                d.put(DEADLINE_AT, deadlineAt);
            } else {
                d.put(REFUSAL, refusal.id());
                d.put(REASON, refusal.text());
            }
            putTime(d, LAST_SIGNAL_AT, s.lastSignalReceived);
            return emit(s, QUESTION_ASKED, keyed(s, "question/" + q.id() + "/asked"), d);
        });
    }

    /**
     * The agent asked answered with {@code signal}. A failure leaves the question as the asker's
     * concern, {@code why} saying why; any other answer wakes the asker, pending until {@code deadlineAt}.
     */
    boolean questionAnswered(ThreadState s, RecheckState.Question q, long deadlineAt, String why) {
        return write(s, () -> {
            ObjectNode d = question(q);
            d.put(SIGNAL, q.answerSignal());
            if (q.reengaged() && q.answer() != null) {
                d.put(ANSWER, q.answer());
            }
            if (s.recheck.extraRoundsChanged(q.id())) {
                d.put(CHANGED, true);
            }
            if (FAILURE.equals(q.answerSignal())) {
                d.put(REASON, why);
            } else {
                d.put(DEADLINE_AT, deadlineAt);
            }
            putTime(d, LAST_SIGNAL_AT, s.lastSignalReceived);
            return emit(s, QUESTION_ANSWERED, keyed(s, "question/" + q.id() + "/answered"), d);
        });
    }

    private ObjectNode question(RecheckState.Question q) {
        ObjectNode d = mapper.createObjectNode();
        d.put(QUESTION_ID, q.id());
        d.put(ASKER, q.asker());
        d.put(TARGET, q.target());
        d.put(QUESTION, q.text());
        if (!q.finding().isEmpty()) {
            d.put(FINDING, q.finding());
        }
        if (q.reengaged()) {
            d.put(REENGAGED, true);
        }
        return d;
    }

    /** A waking or ready signal from an agent starting up put it on the thread's pending list. */
    boolean wake(ThreadState s, String agent, String signal, long deadlineAt) {
        return write(s, () -> {
            ObjectNode d = mapper.createObjectNode();
            d.put(AGENT, agent);
            d.put(SIGNAL, signal);
            d.put(DEADLINE_AT, deadlineAt);
            return emit(s, SIGNAL_APPLIED, keyed(s, "signal/" + agent + "/" + signal + "/" + deadlineAt), d);
        });
    }

    /**
     * An agent's deadline passed and the coordinator recorded a failure for it, as it did
     * for an agent that sent none.
     */
    boolean timedOut(ThreadState s, String agent) {
        return write(s, () -> failure(s, agent, MissingNode.getInstance(), true));
    }

    /**
     * One reading task missed its deadline while its reader is still heard from for another: the failure
     * ends that task alone.
     */
    boolean readingMissed(ThreadState s, String agent, String task) {
        return write(s, () -> missedReading(s, agent, task));
    }

    private boolean missedReading(ThreadState s, String agent, String task) {
        ObjectNode d = mapper.createObjectNode();
        d.put(AGENT, agent);
        d.put(CAUSE, CAUSE_TIMEOUT);
        d.put(SYNTHESIZED, true);
        d.put(READING, task);
        d.set(SILENT_KEYS, strings(List.of()));
        d.set(FAILED_SOURCES, strings(List.of()));
        d.put(MESSAGE_ID, "");
        putTime(d, LAST_SIGNAL_AT, s.lastSignalReceived);
        return emit(s, FAILURE_RECORDED, keyed(s, "failure/" + agent + "/timeout/" + task), d);
    }

    private void putEndedReading(ObjectNode d, ThreadState s, String task, JsonNode msg, boolean synthesized) {
        d.put(READING, task);
        boolean silent = synthesized || ReadingRound.reportsNothing(DiscussionOrchestrator.MSG_FAILURE, msg);
        d.set(silent ? SILENT_KEYS : READ_KEYS, strings(s.readings.readBy(task, ReadingRound.readKeys(msg))));
    }

    /**
     * The thread's reading decision: the settled phase that now waits for it, and the tasks, none when
     * there is nothing to ask for.
     */
    boolean readingDecided(ThreadState s, String basis, List<ReadingTask> tasks) {
        return write(s, () -> {
            ObjectNode d = mapper.createObjectNode();
            d.put(PHASE, s.phase.name());
            d.put("basis", basis);
            var listed = d.putArray(TASKS);
            tasks.forEach(task -> listed.addObject().put(READING, task.id()).put(READER, task.reader())
                    .put(FIND, task.find()).set(KEYS, strings(task.keys())));
            // the decision call's tokens are in the selection totals by now
            d.putObject(FIELD_TOKENS).put("triageIn", s.triageInputTokens).put("triageOut", s.triageOutputTokens);
            return emit(s, READING_DECIDED, keyed(s, "reading-decided"), d);
        });
    }

    /** The thread gathers again: what was asked of whom, and who is awaited until when. */
    boolean briefedAgain(ThreadState s) {
        return write(s, () -> {
            ObjectNode d = mapper.createObjectNode();
            s.secondBrief.writeTo(d.putArray(ASKS));
            d.set(ROSTER, strings(s.phaseRoster.get().members()));
            ObjectNode pending = d.putObject(PENDING);
            new TreeMap<>(s.pendingEvaluations).forEach(pending::put);
            putTime(d, STARTED_AT, s.phaseStarted);
            d.putObject(TOKENS).put("in", s.secondBrief.tokensIn()).put("out", s.secondBrief.tokensOut());
            return emit(s, BRIEFED_AGAIN, keyed(s, "briefed-again"), d);
        });
    }

    /** The id of the message that briefs {@code agent} again: the same after a restart, or null without a log. */
    String secondBriefMessageId(ThreadState s, String agent, String messageType) {
        return ownMessageId(s, "second-brief/" + agent, messageType);
    }

    /** A reading task goes to its reader, pending until {@code deadlineAt}. */
    boolean readingSent(ThreadState s, ReadingTask task, long deadlineAt) {
        return write(s, () -> {
            ObjectNode d = mapper.createObjectNode();
            d.put(READING, task.id());
            d.put(READER, task.reader());
            d.put(DEADLINE_AT, deadlineAt);
            return emit(s, READING_SENT, keyed(s, "reading-sent/" + task.id()), d);
        });
    }

    /** The id of the message that carries {@code taskId}: the same after a restart, or null without a log. */
    String taskMessageId(ThreadState s, String taskId, String messageType) {
        return ownMessageId(s, "reading/" + taskId, messageType);
    }

    private String ownMessageId(ThreadState s, String key, String messageType) {
        boolean logged = enabled && s.trace.opened() && !s.trace.unlogged();
        return logged ? keyed(s, key) + MESSAGE_SUFFIX + messageType : null;
    }

    /** A phase ended because its participants settled; {@code basis} says why. */
    boolean settled(ThreadState s, String basis) {
        return write(s, () -> {
            ObjectNode d = mapper.createObjectNode();
            d.put(PHASE, s.phase.name());
            d.put("basis", basis);
            ObjectNode counts = d.putObject("counts");
            counts.put(AGREE, s.agreeSignals.size());
            counts.put(CONCERN, s.concernSignals.size());
            counts.put("standAside", s.standAsideSignals.size());
            counts.put(BLOCK, s.blockSignals.size());
            counts.put(FAILURE, s.failureSignals.size());
            return emit(s, SETTLED, keyed(s, "settled/" + s.phase.name() + "/" + s.trace.enter(SETTLED + s.phase.name())), d);
        });
    }

    /** The synthesis call is about to begin. */
    boolean synthesisStarted(ThreadState s) {
        return write(s, () -> {
            ObjectNode d = mapper.createObjectNode();
            d.put("agrees", s.agreeSignals.size());
            d.put("concerns", s.concernSignals.size());
            d.put("standAsides", s.standAsideSignals.size());
            return emit(s, SYNTHESIS_STARTED, keyed(s, "synthesis/started/" + s.trace.enter(SYNTHESIS_STARTED)), d);
        });
    }

    /**
     * The answer exists and is about to be published. {@code outcome} is how it came to
     * be: {@code synthesized}, {@code capacity}, {@code no_data}, {@code infrastructure}, {@code direct}, {@code fallback},
     * {@code ceiling} or {@code no_answer}. The answer is in the log before it is on the bus.
     */
    boolean synthesisDone(ThreadState s, String outcome, String channel, String response) {
        return write(s, () -> {
            ObjectNode d = mapper.createObjectNode();
            d.put("outcome", outcome);
            d.put(CHANNEL, channel);
            d.put("response", DiscussionOrchestrator.publishedContent("synthesis", response));
            ObjectNode tokens = d.putObject(FIELD_TOKENS);
            tokens.put("in", s.synthesisInputTokens);
            tokens.put("out", s.synthesisOutputTokens);
            d.put("promptTooLarge", s.synthesisPromptTooLarge);
            return emit(s, SYNTHESIS_DONE, keyed(s, "synthesis/done/" + s.trace.enter(SYNTHESIS_DONE)), d);
        });
    }

    /** A human reply reopened a closed thread: a new round begins with no roster and no signals. */
    boolean reopened(ThreadState s) {
        return write(s, () -> {
            int round = s.trace.nextRound();
            ObjectNode d = mapper.createObjectNode();
            d.put(PHASE_STARTED_AT, s.phaseStarted.toString());
            d.set(ROSTER, mapper.createArrayNode());
            return emit(s, THREAD_REOPENED, s.threadId + "/reopened/" + round, d);
        });
    }

    /** The thread is closed; {@code reason} says how (an outcome of {@link #synthesisDone}, {@code zombie} or {@code no_signals}). */
    boolean closed(ThreadState s, String reason, String channel) {
        return write(s, () -> {
            ObjectNode d = mapper.createObjectNode();
            d.put(REASON, reason);
            d.put(CHANNEL, channel);
            d.put(ADVISORY_PENDING, s.advisoryPending.get());
            if (s.reviewSkipped != null) {
                d.put(REVIEW_SKIPPED, s.reviewSkipped);
            }
            d.put(EXTRA_ROUNDS, s.recheck.extraRounds());
            d.put(EXTRA_ROUNDS_CHANGED, s.recheck.extraRoundsChanged());
            return emit(s, THREAD_CLOSED, keyed(s, "closed"), d);
        });
    }

    // --- the check at close ---

    /**
     * Compares the closed thread's live state with the state the reducer rebuilds from the
     * events the log acknowledged. A mismatch means the log would not rebuild this thread:
     * it is logged as a warning with the differing fields and counted, and nothing else
     * happens, so a mismatch never fails the thread. Pending deadlines are not compared
     * (a heartbeat moves the live one without an event).
     */
    void checkAtClose(ThreadState s) {
        if (!enabled || !s.trace.opened() || s.trace.fenced()) {
            return;
        }
        if (s.trace.unlogged()) {
            metrics.logChecked("unlogged");
            return;
        }
        try {
            List<CoordinatorEvent> events = s.trace.kept();
            if (events == null) {
                log.debug("Thread {} wrote more than {} events; its log is not checked", s.threadId,
                        CoordinatorTrace.MAX_KEPT_EVENTS);
                return;
            }
            List<String> differences = CoordinatorStateReducer.reduce(events).view().differences(ThreadView.of(s));
            metrics.logChecked(differences.isEmpty() ? "match" : "mismatch");
            if (!differences.isEmpty()) {
                log.warn("Coordinator log of thread {} does not rebuild its live state: {}", s.threadId, differences);
            }
        } catch (RuntimeException e) {
            log.warn("The coordinator log of thread {} could not be checked: {}", s.threadId, e.toString());
        }
    }

    // --- building and writing ---

    /**
     * Runs {@code body}, which appends the event, when the log is on and the thread was
     * opened, one event at a time per thread. Returns whether the coordinator may carry
     * out the decision: false only for a fenced thread. An unlogged thread (an append
     * failed) gets no more events and every decision is allowed. A bug while building the
     * event makes the thread unlogged too: its log would be incomplete.
     */
    private boolean write(ThreadState s, BooleanSupplier body) {
        if (!enabled || !s.trace.opened() || s.trace.unlogged()) {
            return true;
        }
        if (s.trace.fenced()) {
            return false;
        }
        try {
            synchronized (s.trace.lock()) {
                // A writer queued on the lock behind one whose append failed or was refused must not append.
                if (s.trace.fenced()) {
                    return false;
                }
                return s.trace.unlogged() || body.getAsBoolean();
            }
        } catch (RuntimeException e) {
            log.debug("A coordinator event for thread {} could not be built ({}: {})", s.threadId,
                    e.getClass().getSimpleName(), LogContent.reason(e));
            markUnlogged(s, "an event that could not be built (" + e + ")");
            return true;
        }
    }

    private boolean subcommittee(ThreadState s, String path, String brief, List<String> technologies,
                                 boolean reasoned) {
        ObjectNode d = mapper.createObjectNode();
        d.put("path", path);
        d.set("members", strings(s.innerCircle));
        putText(d, "brief", brief);
        s.memberTasks.get().writeTo(d, reasoned);
        d.set("technologies", strings(technologies));
        d.set("skills", strings(s.selectedSkills));
        d.put("confidence", s.triageConfidence);
        putText(d, "primaryChannel", s.primaryChannel);
        ObjectNode tokens = d.putObject(FIELD_TOKENS);
        tokens.put("advisoryIn", s.advisoryInputTokens);
        tokens.put("advisoryOut", s.advisoryOutputTokens);
        tokens.put("triageIn", s.triageInputTokens);
        tokens.put("triageOut", s.triageOutputTokens);
        return emit(s, SUBCOMMITTEE_CONVENED, keyed(s, "subcommittee/" + s.trace.enter(SUBCOMMITTEE_CONVENED)), d);
    }

    /** A signal that changes state: the agent, its message, and the deadline and details that go with the kind. */
    private boolean signal(ThreadState s, String agent, String signal, JsonNode msg) {
        ObjectNode d = mapper.createObjectNode();
        d.put(AGENT, agent);
        d.put(SIGNAL, signal);
        String messageId = JsonFields.text(msg, MESSAGE_ID);
        d.put(MESSAGE_ID, messageId);
        Long deadline = s.pendingEvaluations.get(agent);
        if (deadline != null) {
            d.put(DEADLINE_AT, deadline);
        }
        signalDetails(d, s, agent, signal, msg);
        if (!msg.path(FIELD_METADATA).path(RecheckText.FIELD_ANSWERS).asText("").isEmpty()) {
            d.put(REVISES, true);
        }
        String reading = msg.path(FIELD_METADATA).path(ReadingRound.FIELD_READING).asText("");
        if (s.readings.isOpenTo(reading, agent)) {
            d.put(READING, reading);
            d.set(ReadingRound.reportsNothing(signal, msg) ? SILENT_KEYS : READ_KEYS,
                    strings(s.readings.readBy(reading, ReadingRound.readKeys(msg))));
        }
        return emit(s, SIGNAL_APPLIED, keyed(s, "signal/" + agent + "/" + messageKey(s, agent, messageId, msg)), d);
    }

    /**
     * A failure: reported by the agent ({@code msg} is its message), or recorded by the
     * coordinator when the agent's deadline passed ({@code synthesized}, no message).
     */
    private boolean failure(ThreadState s, String agent, JsonNode msg, boolean synthesized) {
        ObjectNode d = mapper.createObjectNode();
        d.put(AGENT, agent);
        d.put(CAUSE, synthesized ? CAUSE_TIMEOUT : CAUSE_REPORTED);
        d.put(SYNTHESIZED, synthesized);
        // A silent agent ends every reading it was sent; a reported failure only the one it names, so neither a
        // late failure of an earlier turn nor the echo of the coordinator's own one ends it.
        String named = msg.path(FIELD_METADATA).path(ReadingRound.FIELD_READING).asText("");
        var ended = s.readings.sentTasks(agent).stream().filter(task -> synthesized || task.equals(named)).toList();
        ended.stream().findFirst().ifPresent(task -> putEndedReading(d, s, task, msg, synthesized));
        if (ended.size() > 1) {
            d.set(ALSO_ENDED, strings(ended.subList(1, ended.size())));
        }
        d.set(FAILED_SOURCES, strings(synthesized ? List.of() : DiscussionOrchestrator.failedSourceNames(msg)));
        String messageId = synthesized ? "" : JsonFields.text(msg, MESSAGE_ID);
        d.put(MESSAGE_ID, messageId);
        putTime(d, LAST_SIGNAL_AT, s.lastSignalReceived);
        // A later missed deadline of the same agent ends another reading, so it is its own event.
        String timeout = ended.isEmpty() ? "timeout" : "timeout/" + ended.get(0);
        String key = synthesized ? timeout : messageKey(s, agent, messageId, msg);
        return emit(s, FAILURE_RECORDED, keyed(s, "failure/" + agent + "/" + key), d);
    }

    /** Where a subcommittee chosen without the reasoning call came from: a fallback selection, or nobody. */
    private static String fallbackPath(ThreadState s) {
        Set<String> circle = s.innerCircle;
        return circle == null || circle.isEmpty() ? "broadcast" : "fallback";
    }

    /** The fields only some signals have: who is a researcher, why an agent could not answer, when it stopped being quiet. */
    private void signalDetails(ObjectNode d, ThreadState s, String agent, String signal, JsonNode msg) {
        if (AGREE.equals(signal)) {
            d.put(RESEARCHER, s.researcherAgents.contains(agent));
        }
        if (WAITING.equals(signal)) {
            d.put(MODEL, msg.path(FIELD_METADATA).path(MODEL).asText(""));
        }
        if (STAND_ASIDE.equals(signal)) {
            capacityDetails(d, msg.path(FIELD_METADATA));
        }
        if (isTerminal(signal)) {
            putTime(d, LAST_SIGNAL_AT, s.lastSignalReceived);
        }
    }

    /** A stand-aside for want of an accelerator names the reason, and for a model too large the model. */
    private static void capacityDetails(ObjectNode d, JsonNode metadata) {
        String reason = metadata.path("reason").asText("");
        if (!DiscussionOrchestrator.isCapacityReason(reason)) {
            return;
        }
        d.put(CAPACITY_REASON, reason);
        String model = metadata.path(MODEL).asText("");
        if (DiscussionOrchestrator.REASON_MODEL_TOO_LARGE.equals(reason) && !model.isEmpty()) {
            d.put(TOO_LARGE_MODEL, model);
        }
    }

    private static String keyed(ThreadState s, String key) {
        return s.threadId + "/" + s.trace.round() + "/" + key;
    }

    /**
     * What tells this agent's messages apart in an event id: the message id, else the
     * message's timestamp, else a count, so two signals from one agent never share an id.
     */
    private static String messageKey(ThreadState s, String agent, String messageId, JsonNode msg) {
        if (!messageId.isEmpty()) {
            return messageId;
        }
        String timestamp = JsonFields.text(msg, "timestamp");
        return timestamp.isEmpty() ? "n" + s.trace.enter("anonymous/" + agent) : timestamp;
    }

    /**
     * Appends the event, stating the last sequence this writer saw on the thread's subject,
     * and returns whether it is in the log. A refusal for a wrong last sequence fences the
     * thread; any other failure is counted and leaves the thread as it was.
     */
    private boolean emit(ThreadState s, String type, String eventId, ObjectNode data) {
        if (s.discussSeq > 0) {
            data.put(DISCUSS_SEQ, s.discussSeq);
        }
        var event = new CoordinatorEvent(eventId, type, s.threadId, s.trace.round(), clock.get(), coordinator, data);
        String subject = subjectFor.apply(s.crew, s.threadId);
        OutageBackoff.Wait wait = s.closeWait.get();
        AppendResult result = wait == null ? eventLog.append(subject, event, s.trace.lastSequence())
                : eventLog.append(subject, event, s.trace.lastSequence(), wait);
        if (result.isAppended()) {
            s.trace.appended(event, result.sequence());
            return true;
        }
        if (result.isFenced()) {
            s.trace.fence();
            metrics.logEventFenced();
            log.warn("Thread {} is written by another coordinator (event {} was refused): this coordinator stops acting on it",
                    s.threadId, eventId);
            return false;
        }
        metrics.logAppendFailed();
        markUnlogged(s, eventId);
        return true;
    }

    /**
     * The thread's log is incomplete from {@code eventId} on: it is not resumable, so no
     * more events are appended, and the discussion carries on without the log. Reported
     * once per thread.
     */
    private void markUnlogged(ThreadState s, String eventId) {
        if (s.trace.markUnlogged(eventId)) {
            metrics.threadUnlogged();
            log.warn("Coordinator log of thread {} is incomplete from event {}: the thread is not resumable and "
                    + "no more is logged for it", s.threadId, eventId);
        }
    }

    private static void putText(ObjectNode d, String field, String value) {
        if (value == null) {
            d.putNull(field);
        } else {
            d.put(field, value);
        }
    }

    private static void putTime(ObjectNode d, String field, Instant value) {
        putText(d, field, value == null ? null : value.toString());
    }

    private ArrayNode strings(Collection<String> values) {
        ArrayNode array = mapper.createArrayNode();
        if (values != null) {
            Collection<String> ordered = values instanceof Set ? new TreeSet<>(values) : values;
            ordered.forEach(array::add);
        }
        return array;
    }
}
