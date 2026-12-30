package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.chat.UnreadResult;
import ai.kubemoot.agent.prompt.PromptFiles;
import ai.kubemoot.agent.util.Stopwatch;
import ai.kubemoot.agent.modelserver.AgentWork;
import ai.kubemoot.agent.tracing.AgentTrace;
import io.opentelemetry.context.Context;
import ai.kubemoot.agent.logging.LogContent;
import ai.kubemoot.agent.requester.Caller;
import ai.kubemoot.agent.requester.Principal;
import ai.kubemoot.agent.requester.Requester;
import ai.kubemoot.agent.requester.TurnContext;
import ai.kubemoot.agent.chat.CallManifest;
import ai.kubemoot.agent.chat.ChatService;
import ai.kubemoot.agent.signal.DeclaredSignals;
import ai.kubemoot.agent.signal.SignalCall;
import ai.kubemoot.agent.chat.TurnContribution;
import ai.kubemoot.agent.signal.SignalScope;
import ai.kubemoot.agent.chat.ContextRejection;
import ai.kubemoot.agent.chat.ReadingScope;
import ai.kubemoot.agent.chat.TurnStoppedException;
import ai.kubemoot.agent.chat.RecheckScope;
import ai.kubemoot.agent.chat.ToolCallFailure;
import ai.kubemoot.agent.config.AgentProperties;
import ai.kubemoot.agent.modelserver.ModelBinding;
import ai.kubemoot.agent.util.AcceleratorLabels;
import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import io.nats.client.Connection;
import io.nats.client.Dispatcher;
import io.nats.client.JetStream;
import io.nats.client.Message;
import io.nats.client.PushSubscribeOptions;
import io.nats.client.api.ConsumerConfiguration;
import io.quarkus.runtime.StartupEvent;
import jakarta.annotation.PreDestroy;
import jakarta.enterprise.context.ApplicationScoped;
import jakarta.enterprise.event.Observes;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

import java.time.Instant;
import java.util.*;
import java.util.concurrent.*;

/**
 * Tooler discussion subscriber — phased protocol.
 *
 * Activates on two orchestrator signals:
 * 1. advisory_ready: Evaluation phase — decide if relevant, use tools, contribute
 * 2. review_ready: Review phase — see others' responses, cross-check, supplement
 *
 * Does NOT activate on thread_start (coordinator generates advisory first).
 * Also handles follow_up and reply for multi-round discussions.
 *
 * Supports two subscription modes:
 * - Core NATS Dispatcher (default): ephemeral subscriptions, fire-and-forget
 * - JetStream push-subscribe: durable consumer with explicit ack, enables KEDA scale-to-zero
 */
@ApplicationScoped
public class DiscussionSubscriber {

    private static final Logger log = LoggerFactory.getLogger(DiscussionSubscriber.class);
    private static final ObjectMapper mapper = new ObjectMapper();

    private static final String NOTHING_TO_ADD = "NOTHING_TO_ADD";
    private static final String THINK_OPEN = "<think>";
    private static final String THINK_CLOSE = "</think>";
    private static final String CONCERN_WORD = "concern";
    /** Signal metadata: the stored tool calls the agent read, as keys and key patterns. */
    static final String SIGNAL_AGREE = "agree";
    static final String SIGNAL_CONCERN = "concern";
    static final String SIGNAL_BLOCK = "block";
    static final String SIGNAL_STAND_ASIDE = "stand_aside";
    /** Published once when an agent starts waiting for GPU capacity. */
    private static final String SIGNAL_WAITING = "waiting";
    private static final String SIGNAL_EVALUATING = "evaluating";
    /**
     * The accelerator label of a signal sent before its inference call is placed.
     * The scheduler picks the server when the call is made, so the signal names none;
     * the signals sent after the call name the server it ran on.
     */
    static final String NOT_PLACED = "";
    /**
     * First-class consensus signal for "agent tried to evaluate but couldn't
     * complete due to infrastructure failure" (MCP tool timeout, model OOM,
     * etc.). Distinct from stand_aside (which is "agent chose not to weigh
     * in"). Carries structured cause metadata so the coordinator's settle
     * logic, dashboard, and GapDetector can distinguish "no relevant
     * tooler" from "toolers exist but their tools failed."
     */
    static final String SIGNAL_FAILURE = "failure";

    // JSON field name constants (used in NATS message construction/parsing)
    private static final String FIELD_MESSAGE_ID = "messageId";
    private static final String FIELD_THREAD_ID = "threadId";
    private static final String FIELD_AGENT_NAME = "agentName";
    private static final String FIELD_MESSAGE_TYPE = "messageType";
    private static final String FIELD_CONTENT = "content";
    private static final String FIELD_CHANNEL = "channel";
    private static final String FIELD_TIMESTAMP = "timestamp";
    private static final String FIELD_METADATA = "metadata";
    private static final String FIELD_MODEL = "model";
    private static final String FIELD_INNER_CIRCLE = "innerCircle";

    // The most characters of an agent's own statement in a contribution. The descriptions of the files
    // it produced and the results it posts follow the statement whole (the ledger keeps them under its
    // own caps), so the statement is cut and the manifest never is.
    static final int STATEMENT_MAX_CHARS = 24_000;
    // The most characters of any signal's content: a cut statement (with its "..."), the blank line, and
    // the manifest with all the results it may post. A contribution never exceeds this, so the cut
    // that guards the bus never falls inside a result block. At up to 4 bytes a character this is
    // under 200 KB, far below the 1 MB message size NATS allows by default.
    static final int CONTENT_MAX_CHARS = STATEMENT_MAX_CHARS + "...".length() + 2
            + CallManifest.MAX_CHARS + CallManifest.MAX_INLINE_CHARS;
    // Eviction caps for the in-memory dedup/context caches; cleared wholesale past these.
    private static final int MAX_PROCESSED_MESSAGES = 5000;
    private static final int MAX_THREAD_CONTEXT_ENTRIES = 500;

    // Failure-signal truncation caps (chars), by purpose.
    // Full error detail stored in failure metadata.lastError.
    private static final int ERROR_DETAIL_CHARS = 500;
    // Short error snippet echoed into a warning log line.
    private static final int ERROR_LOG_PREVIEW_CHARS = 200;
    // Error summary placed in the failure signal's user-visible content field.
    private static final int FAILURE_CONTENT_CHARS = 300;

    // Discussion heartbeat schedule (seconds): initial delay then fixed period.
    private static final long HEARTBEAT_INITIAL_DELAY_SECONDS = 15;
    private static final long HEARTBEAT_PERIOD_SECONDS = 30;
    // Period (minutes) between rate-limiter and stale-thread cleanup sweeps.
    private static final long CLEANUP_INTERVAL_MINUTES = 5;

    // Message type constants
    private static final String MSG_THREAD_START = "thread_start";
    private static final String MSG_ADVISORY_READY = "advisory_ready";
    private static final String MSG_REVIEW_READY = "review_ready";
    private static final String MSG_REPLY = "reply";
    private static final String ROLE_ANALYST = "analyst";

    // Conversation context field constants
    private static final String FIELD_QUERY = "query";
    private static final String FIELD_RESPONSE = "response";

    private final NatsConnectionProvider natsProvider;
    private final ChatService chatService;
    /** Claims that point to their sources, as a review reads them; off unless the Crew turns them on. */
    private final ClaimsWiring claimsWiring;
    private final DiscussionRateLimiter rateLimiter;
    private final DiscussionMetrics metrics;
    private final AgentProperties properties;
    private final List<String> channels;
    private final boolean tooler;
    private final String priority;
    private final String jetstreamConsumer;
    /** Trigger message types for this agent, selected by its discuss-role. */
    private final Set<String> triggerTypes;
    /**
     * Loads skill ADL bodies from the per-crew ConfigMap mount. Reads ONLY the
     * coordinator-selected names for each thread (progressive disclosure). The
     * dir is injected so tests can supply a temp directory without touching the
     * real /app/config/skills path.
     */
    private SkillBodyLoader skillBodyLoader;
    /** The kinds of signal the crew's archetype declares; empty when the signal tool is not offered. */
    private final DeclaredSignals declaredSignals;
    /**
     * The question the recheck turn running on this thread answers; its verdict carries it as
     * metadata.answers. Bound to the turn's own thread, so another run on the same discussion
     * thread never counts as the answer.
     */
    private final ThreadLocal<String> answering = new ThreadLocal<>();
    /** The reading task of the turn on this thread, and the reads it has made. */
    private final ThreadLocal<String> readingTask = new ThreadLocal<>();
    private final ThreadLocal<ReadingScope> readingScope = new ThreadLocal<>();

    private final ConcurrentHashMap<String, List<ThreadMessage>> threadContext = new ConcurrentHashMap<>();
    private final ConcurrentHashMap<String, List<String>> threadTechnologies = new ConcurrentHashMap<>();
    private final ConcurrentHashMap<String, List<?>> threadConversationContext = new ConcurrentHashMap<>();
    // The user's question per thread, from its thread_start, for knowledge retrieval.
    private final ConcurrentHashMap<String, String> threadQuestions = new ConcurrentHashMap<>();
    // The requester's time zone and local date-time per thread, from its thread_start, for tool calls.
    private final ConcurrentHashMap<String, Requester> threadRequesters = new ConcurrentHashMap<>();
    // The conversation and the asking principal per thread, from its thread_start only, for tool calls.
    private final ConcurrentHashMap<String, Caller> threadCallers = new ConcurrentHashMap<>();
    /** Selected skill names broadcast by the coordinator in advisory_ready, keyed by threadId. */
    private final ConcurrentHashMap<String, List<String>> threadSelectedSkills = new ConcurrentHashMap<>();
    private final Set<String> processedMessages = ConcurrentHashMap.newKeySet();
    /** What the platform has told each discussion about an agent's degraded turns. */
    private final DegradedNotices degradedNotices = new DegradedNotices();
    private final Set<String> closedThreads = ConcurrentHashMap.newKeySet();
    /**
     * The threads this agent is evaluating now, each with whether the evaluation has already
     * published its one terminal signal (see {@link #isTerminal}). A signal sent outside an
     * evaluation, such as a ratification, finds no entry and records nothing.
     */
    private final Map<String, Boolean> evaluations = new ConcurrentHashMap<>();

    /** The triage call of each conversation this agent went on to evaluate, so its placement rides on the evaluation's signal. */
    private final Map<String, ai.kubemoot.agent.chat.ModelUse> triageUses = new ConcurrentHashMap<>();
    /** Wake-ups for agents waiting for GPU capacity, run when their thread ends. */
    private final ConcurrentHashMap<String, List<Runnable>> threadEndWakers = new ConcurrentHashMap<>();
    // Ensure the artifact Object Store bucket once per process (idempotent create).

    private final ScheduledExecutorService scheduler = Executors.newScheduledThreadPool(2);
    /** Reading turns run here, several at once; every other turn runs on {@link #scheduler}. */
    private final ReadingTurns readingTurns = new ReadingTurns();
    /** Stands between the thread and the reading task in the name of that task's conversation. */
    private static final String TASK_MARK = "#";
    /**
     * The reading tasks accepted and not yet started, by their conversation, each with the heartbeat
     * that keeps the coordinator waiting for it. A task whose thread ends is taken out and never starts.
     */
    private final Map<String, java.util.concurrent.ScheduledFuture<?>> waitingReadings = new ConcurrentHashMap<>();
    // Visible for testing
    volatile long heartbeatInitialDelaySeconds = HEARTBEAT_INITIAL_DELAY_SECONDS;
    /**
     * Plans first calls at selection on its own thread, so a plan never queues behind
     * a long-running evaluation and a needed load still overlaps triage.
     */
    private final java.util.concurrent.ExecutorService planner = Executors.newSingleThreadExecutor(r -> {
        Thread t = new Thread(r, "discussion-call-planner");
        t.setDaemon(true);
        return t;
    });

    // Caller/tooler agents act in the EVALUATING phase (advisory_ready) and
    // multi-round turns (follow_up, reply). They do NOT trigger on review_ready:
    // re-triaging every agent in the review phase caused an all-agents re-triage
    // storm, so review_ready stays off their trigger set.
    // They do wake on the coordinator's draft (when they are on its roster): the contributors
    // ratify the answer before it is released.
    // Every role wakes when the coordinator relays a clarifying question to it, and when its own
    // question is answered (each scoped by the message's inner circle to the one agent).
    private static final Set<String> TOOLER_TRIGGERS = Set.of(
            MSG_ADVISORY_READY, "follow_up", MSG_REPLY, RatifyText.MSG_DRAFT,
            RecheckText.MSG_QUESTION_ASKED, RecheckText.MSG_QUESTION_ANSWERED, ReadingRound.MSG_READING_TASK,
            SecondBrief.MSG_SECOND_BRIEF
    );
    // Analyst agents act in the REVIEW phase only. review_ready is re-enabled as a
    // trigger SCOPED to this role — only analysts wake on it, so the old storm
    // cannot recur. review_ready MAY carry an innerCircle when the coordinator
    // selected domain-relevant analysts (Coordinator Domain-Scoped Analyst
    // Subcommittee); isExcludedByInnerCircle gates on it the same as advisory_ready,
    // so a non-selected analyst silently skips. When no analysts were selected the
    // innerCircle is absent and all analysts review (the prior behavior). The
    // analyst reasons over the callers' gathered data the EVALUATING phase produced
    // (already accumulated in thread context).
    private static final Set<String> ANALYST_TRIGGERS = Set.of(MSG_REVIEW_READY, RatifyText.MSG_DRAFT,
            RecheckText.MSG_QUESTION_ASKED, RecheckText.MSG_QUESTION_ANSWERED, ReadingRound.MSG_READING_TASK);

    /** The trigger message types an agent acts on, by its discuss-role. */
    static Set<String> triggerTypesFor(String role) {
        return ROLE_ANALYST.equalsIgnoreCase(role) ? ANALYST_TRIGGERS : TOOLER_TRIGGERS;
    }

    // Single constructor: Quarkus ArC requires one constructor (or one annotated
    // @Inject). A second constructor silently dropped this bean's @Observes
    // StartupEvent observer in the native image, so toolers never subscribed.
    // SkillBodyLoader is built here from the env; tests override it via
    // setSkillBodyLoaderForTest so they need no second constructor.
    public DiscussionSubscriber(
            NatsConnectionProvider natsProvider,
            ChatService chatService,
            DiscussionMetrics metrics,
            AgentProperties properties
    ) {
        this.natsProvider = natsProvider;
        this.chatService = chatService;
        this.metrics = metrics;
        this.claimsWiring = ClaimsWiring.configured(natsProvider, chatService, metrics);
        this.properties = properties;
        this.skillBodyLoader = new SkillBodyLoader(System.getenv("KUBEMOOT_SKILLS_DIR"));
        this.tooler = properties.discuss().tooler();
        this.priority = properties.discuss().priority();
        this.jetstreamConsumer = properties.discuss().jetstreamConsumer().orElse(null);
        this.triggerTypes = triggerTypesFor(properties.discuss().role());
        var declared = properties.discuss().signals();
        this.declaredSignals = DeclaredSignals.parse(declared);
        this.rateLimiter = new DiscussionRateLimiter(
                properties.discuss().maxInferencesPerMinute(),
                properties.discuss().maxContributionsPerThread()
        );

        String channelsConfig = properties.discuss().channels().orElse("");
        if (!channelsConfig.isEmpty()) {
            this.channels = Arrays.asList(channelsConfig.split(","));
        } else {
            this.channels = List.of();
        }
    }

    /** Test seam: retry on a short backoff so a test waits on the state, not on 30 s. */
    void setSubscribeRetryForTest(SubscribeRetry retry) {
        this.subscribeRetry = retry;
    }

    /** Test seam: override the skill body loader with a temp-dir-backed one. */
    void setSkillBodyLoaderForTest(SkillBodyLoader loader) {
        this.skillBodyLoader = loader;
    }

    private SubscribeRetry subscribeRetry = new SubscribeRetry("discussion-subscriber");

    void onStart(@Observes StartupEvent event) {
        if (!tooler) {
            log.info("Agent discuss-role is observer — tooler subscriber disabled");
            return;
        }

        if ("high".equalsIgnoreCase(priority) || "low".equalsIgnoreCase(priority)) {
            log.info("Agent priority is {} — tooler subscriber defers to dedicated subscriber", priority);
            return;
        }

        if (channels.isEmpty()) {
            log.info("No discussion channels configured — subscriber inactive");
            return;
        }

        if (!natsProvider.isConfigured()) {
            log.info("NATS not configured — discussion subscriber disabled");
            return;
        }

        if (!subscribeRetry.attemptOrRetry(this::trySubscribe)) {
            log.info("NATS not yet available - the subscription is retried with backoff");
        }
    }

    @PreDestroy
    void stopRetrying() {
        subscribeRetry.stop();
        readingTurns.shutdown();
        waitingReadings.values().forEach(heartbeat -> heartbeat.cancel(false));
        waitingReadings.clear();
    }

    boolean trySubscribe() {
        Connection conn = natsProvider.getConnection();
        if (conn == null) return false;

        if (jetstreamConsumer != null && !jetstreamConsumer.isEmpty()) {
            return tryJetStreamSubscribe(conn);
        }
        return tryDispatcherSubscribe(conn);
    }

    /**
     * JetStream push-subscribe mode: uses a durable consumer created by the operator.
     * The consumer's server-side filter subjects handle channel matching.
     * Messages require explicit ack — ack after signal published or immediately for non-triggers.
     */
    private boolean tryJetStreamSubscribe(Connection conn) {
        boolean subscribed = SubscribeRetry.onNewDispatcher(conn, "Discussion JetStream", dispatcher -> {
            JetStream js = conn.jetStream();

            // Bind to the existing durable consumer (created by the operator): the crew's stream is named
            // (the agent's user may not list streams) and nothing is created if the consumer is missing.
            // Use wildcard subject — the consumer's server-side filter subjects define what we actually receive.
            CrewScope scope = natsProvider.scope();
            String stream = scope.discussStream();
            PushSubscribeOptions opts = PushSubscribeOptions.builder()
                    .stream(stream)
                    .durable(jetstreamConsumer)
                    .bind(true)
                    .build();

            js.subscribe(scope.discussWildcard(), dispatcher, msg -> {
                // A consumer of another crew's stream can aim its messages at this subscription's delivery
                // subject; only what the crew's own stream delivered is handled (and acknowledged).
                if (!ProvenanceCheck.acceptFromStream(msg, stream, "Discussion JetStream")) {
                    return;
                }
                try {
                    handleJetStreamMessage(msg);
                } catch (Exception e) {
                    log.warn("Error handling JetStream message on {}: {}", msg.getSubject(), LogContent.reason(e));
                    // Ack on error to prevent infinite redelivery of poison messages
                    msg.ack();
                }
            }, false, opts);
            startCleanup();
        });
        if (!subscribed) {
            return false;
        }

        log.info("Discussion subscriber active (JetStream, priority={}) consumer={} for agent: {}",
                priority, jetstreamConsumer, properties.agentName());
        return true;
    }

    /** Starts the periodic cleanup; called last in a subscribe attempt, so a failed attempt starts none. */
    private void startCleanup() {
        scheduler.scheduleAtFixedRate(() -> {
            rateLimiter.cleanup();
            cleanupOldThreads();
        }, CLEANUP_INTERVAL_MINUTES, CLEANUP_INTERVAL_MINUTES, TimeUnit.MINUTES);
    }

    /** Subscribes the broadcast subject and every configured channel on the dispatcher. */
    private void subscribeChannels(Dispatcher dispatcher) {
        CrewScope scope = natsProvider.scope();
        String broadcastSubject = scope.channelWildcard("broadcast");
        dispatcher.subscribe(broadcastSubject, msg -> {
            if (!ProvenanceCheck.acceptCore(msg, "Discussion broadcast")) {
                return;
            }
            try {
                handleMessage(msg.getSubject(), new String(msg.getData()), AgentTrace.extract(msg.getHeaders()));
            } catch (Exception e) {
                log.warn("Error handling broadcast message on {}: {}", msg.getSubject(), LogContent.reason(e));
            }
        });
        log.info("Subscribed to broadcast: {}", broadcastSubject);

        for (String channel : channels) {
            String subject = scope.channelWildcard(channel);
            dispatcher.subscribe(subject, msg -> {
                if (!ProvenanceCheck.acceptCore(msg, "Discussion channel")) {
                    return;
                }
                try {
                    handleMessage(msg.getSubject(), new String(msg.getData()), AgentTrace.extract(msg.getHeaders()));
                } catch (Exception e) {
                    log.warn("Error handling discussion message on {}: {}", msg.getSubject(), LogContent.reason(e));
                }
            });
            log.info("Subscribed to discussion channel: {}", subject);
        }
    }

    /**
     * Core NATS Dispatcher mode (default): ephemeral subscriptions, fire-and-forget.
     * Original behavior - backward compatible when no JetStream consumer is configured.
     */
    private boolean tryDispatcherSubscribe(Connection conn) {
        boolean subscribed = SubscribeRetry.onNewDispatcher(conn, "Discussion channels", dispatcher -> {
            subscribeChannels(dispatcher);
            startCleanup();
        });
        if (!subscribed) {
            return false;
        }

        log.info("Discussion subscriber active (Dispatcher, priority={}) on {} channels for agent: {}",
                priority, channels.size(), properties.agentName());
        return true;
    }

    /**
     * Handle a JetStream message with explicit ack management.
     * - Non-trigger messages (thread context, closed threads): ack immediately
     * - Irrelevant messages: ack after publishing stand_aside
     * - Relevant messages: ack after evaluateAndRespond completes
     */
    // Visible for testing
    void handleJetStreamMessage(Message natsMsg) {
        String subject = natsMsg.getSubject();
        String data = new String(natsMsg.getData());

        try {
            var evaluation = admitForEvaluation(data);
            if (evaluation == null) {
                natsMsg.ack();
                return;
            }
            var parent = AgentTrace.extract(natsMsg.getHeaders());
            start(parent, subject, evaluation, natsMsg::ack);

        } catch (Exception e) {
            handleAdmissionError(subject, e, "JetStream discussion message");
            natsMsg.ack();
        }
    }

    /**
     * Handle a core NATS Dispatcher message (no ack needed).
     */
    private void handleMessage(String subject, String data, Context parent) {
        try {
            var evaluation = admitForEvaluation(data);
            if (evaluation == null) {
                return;
            }
            start(parent, subject, evaluation, () -> { });

        } catch (Exception e) {
            handleAdmissionError(subject, e, "discussion message");
        }
    }

    // Visible for testing: true when every reading turn ended, after stopRetrying
    boolean awaitReadingTurns(long seconds) throws InterruptedException {
        return readingTurns.awaitTermination(seconds);
    }

    /**
     * Hands the turn to the pool it runs on; {@code done} runs when the turn is over, or at once when it
     * will never run.
     */
    private void start(Context parent, String subject, PendingEvaluation evaluation, Runnable done) {
        Runnable turn = () -> {
            try {
                tracedTurn(parent, subject, evaluation);
            } finally {
                done.run();
            }
        };
        if (!isReadingTask(evaluation.trigger())) {
            scheduler.submit(turn);
        } else if (!startReading(subject, evaluation, turn, done)) {
            done.run();
        }
    }

    /**
     * Accepts a reading turn: says at once, and again while it waits for a thread, that the task is in
     * hand. False when there is no room, which is published as the task's failure so the coordinator
     * does not wait for it.
     */
    private boolean startReading(String subject, PendingEvaluation evaluation, Runnable turn, Runnable done) {
        String threadId = evaluation.threadId();
        String key = readingConversation(threadId, evaluation.readingTask());
        var running = Map.<String, Object>of(ReadingRound.FIELD_RUNNING, evaluation.readingTask());
        waitingReadings.put(key, startHeartbeat(subject, threadId, running));
        boolean accepted = readingTurns.offer(() -> {
            var waiting = waitingReadings.remove(key);
            if (waiting == null) {
                done.run(); // its thread ended while it waited
                return;
            }
            waiting.cancel(false);
            turn.run();
        });
        if (accepted) {
            publishHeartbeat(subject, threadId, running);
        } else {
            refuseReading(subject, evaluation, key);
        }
        return accepted;
    }

    private void refuseReading(String subject, PendingEvaluation evaluation, String key) {
        var heartbeat = waitingReadings.remove(key);
        if (heartbeat != null) {
            heartbeat.cancel(false);
        }
        log.warn("Thread {} - no reading turn free for task {}", evaluation.threadId(), evaluation.readingTask());
        readingTask.set(evaluation.readingTask()); // so the refusal ends no other turn of the thread
        try {
            publishSignal(subject, evaluation.threadId(), SIGNAL_FAILURE, "", SignalTiming.NONE, NOT_PLACED,
                    Map.of(ReadingRound.FIELD_READING, evaluation.readingTask(), MetaKeys.FAILURE_TYPE, "no_turn_free"));
        } finally {
            readingTask.remove();
        }
    }

    /** The thread ended: none of its waiting reading tasks starts. */
    private void dropWaitingReadings(String threadId) {
        String prefix = readingConversation(threadId, "");
        waitingReadings.entrySet().removeIf(waiting -> {
            boolean ofThread = waiting.getKey().startsWith(prefix);
            if (ofThread) {
                waiting.getValue().cancel(false);
            }
            return ofThread;
        });
    }

    /** The conversation a reading task of the thread runs in, as {@link #conversationFor} names it. */
    private static String readingConversation(String threadId, String task) {
        return threadId + TASK_MARK + task;
    }

    /**
     * A message that could not be admitted. A thread that cannot be put into words for this agent (a prompt file
     * it needs is missing, say) is published as a failure signal, so the coordinator does not wait for an answer
     * that will never come; any other error is logged. Both the JetStream and the core handler end here.
     */
    private void handleAdmissionError(String subject, Exception e, String what) {
        if (e instanceof AdmissionFailure f) {
            log.warn("Could not read thread {} for {}: {}", f.threadId, properties.agentName(), LogContent.reason(f.cause));
            publishExceptionAsFailure(subject, f.threadId, f.cause, "Reading the thread", 0L, Stopwatch.start(), NOT_PLACED);
            return;
        }
        log.warn("Failed to handle {}: {}", what, LogContent.reason(e));
    }

    /** The failure to format the thread of a message this agent is to evaluate. */
    private static final class AdmissionFailure extends RuntimeException {
        private static final long serialVersionUID = 1L;
        final transient String threadId;
        final transient Exception cause;

        AdmissionFailure(String threadId, Exception cause) {
            super(cause);
            this.threadId = threadId;
            this.cause = cause;
        }
    }

    private String formatThreadForTurn(List<ThreadMessage> messages, String threadId) {
        try {
            return formatThread(messages, threadId);
        } catch (RuntimeException e) {
            throw new AdmissionFailure(threadId, e);
        }
    }

    /**
     * One turn: this agent's pass over the message, a span under the trace context the message
     * carried, current while the agent evaluates and publishes, so its signals and model and
     * tool calls hang under it.
     */
    private void tracedTurn(Context parent, String subject, PendingEvaluation evaluation) {
        var span = AgentTrace.startTurn(parent, evaluation.threadId(), evaluation.trigger(), properties.agentName());
        try (var ignored = span.makeCurrent()) {
            if (RatifyText.MSG_DRAFT.equals(evaluation.trigger())) {
                ratifyAndRespond(subject, evaluation.threadId(), evaluation.conversation(), evaluation.round(),
                        evaluation.draftId());
            } else if (isRecheckTrigger(evaluation.trigger())) {
                recheckAndRespond(subject, evaluation);
            } else if (isReadingTask(evaluation.trigger())) {
                readAndRespond(subject, evaluation);
            } else if (isSecondBrief(evaluation.trigger())) {
                gatherAgain(subject, evaluation);
            } else {
                evaluateAndRespond(subject, evaluation.threadId(), evaluation.conversation(), evaluation.selected());
            }
        } catch (RuntimeException e) {
            AgentTrace.fail(span, e);
            throw e;
        } finally {
            span.end();
        }
    }

    /** A discussion message this agent will evaluate, with the thread formatted for the prompt. */
    record PendingEvaluation(String threadId, String conversation, boolean selected, String trigger, int round,
                             String draftId, Recheck recheck, String readingTask) {
        PendingEvaluation(String threadId, String conversation, boolean selected, String trigger, int round,
                          String draftId, Recheck recheck) {
            this(threadId, conversation, selected, trigger, round, draftId, recheck, "");
        }

        PendingEvaluation(String threadId, String conversation, boolean selected, String trigger, int round,
                          String draftId) {
            this(threadId, conversation, selected, trigger, round, draftId, Recheck.NONE);
        }

        PendingEvaluation(String threadId, String conversation, boolean selected, String trigger) {
            this(threadId, conversation, selected, trigger, 0, "");
        }

        PendingEvaluation(String threadId, String conversation, boolean selected) {
            this(threadId, conversation, selected, "");
        }
    }

    /**
     * Shared intake for both delivery paths: records the message in the thread state
     * and returns the evaluation to run, or null when this agent does not respond
     * (its own or an already-seen message, a closed thread, a non-trigger type, the
     * rate limit, or not selected by the coordinator).
     */
    // Visible for testing
    PendingEvaluation admitForEvaluation(String data) throws java.io.IOException {
        var msg = mapper.readTree(data);
        String messageType = JsonFields.text(msg, FIELD_MESSAGE_TYPE);
        String threadId = JsonFields.text(msg, FIELD_THREAD_ID);
        String agentName = JsonFields.text(msg, FIELD_AGENT_NAME);
        String content = JsonFields.text(msg, FIELD_CONTENT);
        String messageId = JsonFields.text(msg, FIELD_MESSAGE_ID);

        if (properties.agentName().equals(agentName) || isAlreadyProcessed(messageId)) {
            return null;
        }

        int ratifyRound = msg.path(FIELD_METADATA).path(RatifyText.FIELD_RATIFIES).asInt(0);
        // A reading task and a second brief are for one agent's turn alone, so they stay out of the thread
        // the agents reason over.
        if (ratifyRound == 0 && !isDirectedBrief(messageType)) {
            // Replies to a draft are verdicts, not findings: they stay out of the thread the agents reason over.
            trackThreadState(threadId, agentName, messageType, ownAdvisory(msg, messageType, content),
                    claimsWiring.evidenceOf(msg, FIELD_METADATA));
        }
        extractMetadata(data, messageType, threadId);

        if (!isEvaluationTrigger(data, messageType, threadId)) {
            return null;
        }

        // Subcommittee selection belongs to the coordinator (resume model via
        // vector pre-filter, or its LLM triage over the same resumes, which
        // embed each agent's keywords). isExcludedByInnerCircle has already
        // dropped non-selected agents; a redundant agent-side keyword gate only
        // vetoed correct semantic picks (e.g. "activity" vs literal "utilization"),
        // so there is none. A selected agent is relevant by definition.
        log.info("Evaluating thread {} on trigger '{}' for agent {} (selected by coordinator)",
                threadId, messageType, properties.agentName());
        return evaluationOf(data, msg, messageType, threadId, content);
    }

    /** The turn a message that selects this agent asks for. */
    private PendingEvaluation evaluationOf(String data, JsonNode msg, String messageType, String threadId,
                                           String content) {
        boolean draft = RatifyText.MSG_DRAFT.equals(messageType);
        int round = draft ? msg.path(FIELD_METADATA).path("round").asInt(1) : 0;
        String draftId = draft ? msg.path(FIELD_METADATA).path(RatifyText.FIELD_DRAFT_ID).asText("") : "";
        var recheck = isRecheckTrigger(messageType) ? Recheck.of(msg.path(FIELD_METADATA)) : Recheck.NONE;
        if (isReadingTask(messageType)) {
            // A reader starts fresh: the task is all it is given of the thread.
            return new PendingEvaluation(threadId, content, isExplicitlySelected(data), messageType, round, draftId,
                    recheck, msg.path(FIELD_METADATA).path(ReadingRound.FIELD_READING).asText(""));
        }
        // A second brief is not tracked, so it may be the first this agent hears of the thread.
        var thread = isSecondBrief(messageType)
                ? formatThreadForTurn(threadContext.getOrDefault(threadId, List.of()), threadId) + "\n\n" + content
                : formatThreadForTurn(threadContext.get(threadId), threadId);
        return new PendingEvaluation(threadId, thread, isExplicitlySelected(data), messageType, round, draftId,
                recheck);
    }

    /**
     * The clarifying question a recheck turn is about: its id, who asked, and who answered (the
     * agent asked to recheck). {@link #NONE} on every other turn.
     */
    record Recheck(String questionId, String askedBy, String answeredBy, boolean reengaged) {
        static final Recheck NONE = new Recheck("", "", "", false);

        /** A recheck of a finding, not a re-engagement. */
        Recheck(String questionId, String askedBy, String answeredBy) {
            this(questionId, askedBy, answeredBy, false);
        }

        static Recheck of(JsonNode meta) {
            return new Recheck(meta.path(RecheckText.FIELD_QUESTION_ID).asText(""),
                    meta.path(RecheckText.FIELD_ASKED_BY).asText(""),
                    meta.path(RecheckText.FIELD_ANSWERED_BY).asText(""),
                    meta.path(RecheckText.FIELD_REENGAGED).asBoolean(false));
        }
    }

    /** Rate-limit permits taken for the thread. Visible for testing. */
    int rateLimitPermits(String threadId) {
        return rateLimiter.getThreadCount(threadId);
    }

    /** True when the message id was seen before; records it otherwise. */
    private boolean isAlreadyProcessed(String messageId) {
        return !messageId.isEmpty() && !processedMessages.add(messageId);
    }

    /**
     * True when the message should start an evaluation: an open thread, a trigger
     * type, a rate-limit permit, and this agent not excluded by the inner circle.
     * Checked in that order; the rate limiter takes a permit only when reached.
     */
    private boolean isEvaluationTrigger(String data, String messageType, String threadId) {
        return !closedThreads.contains(threadId)
                && triggerTypes.contains(messageType)
                && withinRateLimit(messageType, threadId)
                && !isExcludedByInnerCircle(data, threadId);
    }

    /**
     * Ratifying the draft, answering a clarifying question and reading a stored result are owed to the
     * thread, not contributions the limit may refuse; anything else takes a permit.
     */
    private boolean withinRateLimit(String messageType, String threadId) {
        return isOwedTurn(messageType) || rateLimiter.tryAcquire(threadId);
    }

    private static boolean isOwedTurn(String messageType) {
        return RatifyText.MSG_DRAFT.equals(messageType) || isRecheckTrigger(messageType)
                || isDirectedBrief(messageType);
    }

    /** A message that briefs this agent alone: a reading task, or a second brief. */
    private static boolean isDirectedBrief(String messageType) {
        return isReadingTask(messageType) || isSecondBrief(messageType);
    }

    private static boolean isSecondBrief(String messageType) {
        return SecondBrief.MSG_SECOND_BRIEF.equals(messageType);
    }

    private static boolean isReadingTask(String messageType) {
        return ReadingRound.MSG_READING_TASK.equals(messageType);
    }

    /** True for the two messages of the clarifying-question round that wake an agent. */
    static boolean isRecheckTrigger(String messageType) {
        return RecheckText.MSG_QUESTION_ASKED.equals(messageType)
                || RecheckText.MSG_QUESTION_ANSWERED.equals(messageType);
    }

    /**
     * What this agent reads of a message. The advisory carries one task per convened member:
     * an agent reads its own task, or the shared brief when it has none. Every other message,
     * and an advisory without tasks, is read as it was sent.
     */
    // Visible for testing
    String ownAdvisory(JsonNode msg, String messageType, String content) {
        if (!"advisory".equals(messageType)) {
            return content;
        }
        JsonNode tasks = msg.path(FIELD_METADATA).path(MemberTasks.FIELD);
        if (!tasks.isObject()) {
            return content;
        }
        JsonNode own = tasks.path(properties.agentName());
        return own.isTextual() ? own.asText() : msg.path(FIELD_METADATA).path(MemberTasks.SHARED_BRIEF).asText("");
    }

    private void trackThreadState(String threadId, String agentName, String messageType, String content,
                                  JsonNode evidence) {
        // A person's stop ends the turn for the agents too: work in flight drops its result and a
        // wait for an accelerator ends, without waiting for the coordinator's close.
        if ("synthesis".equals(messageType) || "thread_close".equals(messageType)
                || "stop_requested".equals(messageType)) {
            closedThreads.add(threadId);
            dropWaitingReadings(threadId);
            degradedNotices.forget(threadId);
            wakeThreadEnd(threadId);
        }
        if (MSG_REPLY.equals(messageType) && "human".equals(agentName)) {
            closedThreads.remove(threadId);
        }
        var messages = threadContext.computeIfAbsent(threadId, k -> new CopyOnWriteArrayList<>());
        messages.add(new ThreadMessage(agentName, messageType, content, Instant.now(), evidence));
    }

    /**
     * Extract metadata (technologies, conversation context, selected skills) from
     * thread_start/advisory_ready messages. All extractions are best-effort:
     * a parse failure in any field must not abort message handling.
     */
    private void extractMetadata(String data, String messageType, String threadId) {
        if (!MSG_THREAD_START.equals(messageType) && !MSG_ADVISORY_READY.equals(messageType)) {
            return;
        }
        try {
            var msgNode = mapper.readTree(data);
            if (MSG_THREAD_START.equals(messageType)) {
                recordQuestion(threadId, DiscussionOrchestrator.extractUserQuery(msgNode));
            }
            if (!msgNode.has(FIELD_METADATA)) {
                return;
            }
            var meta = msgNode.get(FIELD_METADATA);
            extractTechnologies(meta, threadId);
            extractConversationContext(meta, threadId);
            extractSelectedSkills(meta, threadId);
            extractRequester(meta, threadId);
            if (MSG_THREAD_START.equals(messageType)) {
                extractCaller(meta, threadId);
            }
        } catch (Exception ignored) {
            // Metadata is best-effort enrichment; a malformed message must not
            // abort message handling, so parse failures are silently skipped.
        }
    }

    /** Keeps the thread's requester when the message carries a usable one; an invalid value is ignored. */
    private void extractRequester(JsonNode meta, String threadId) {
        Requester.fromJson(meta.get(Requester.METADATA_KEY))
                .ifPresent(requester -> threadRequesters.putIfAbsent(threadId, requester));
    }

    /**
     * Keeps the thread's conversation and principal from its thread_start. The first one wins, so a
     * later message cannot rebind the thread to another person. A principal that is not well formed
     * reads as none; a thread_start with neither a conversation nor a usable principal keeps nothing.
     */
    private void extractCaller(JsonNode meta, String threadId) {
        JsonNode conversation = meta.get(Caller.META_CONVERSATION_ID);
        String conversationId = conversation != null && conversation.isTextual() ? conversation.asText() : null;
        var principal = Principal.fromJson(meta.get(Principal.METADATA_KEY)).orElse(null);
        var caller = new Caller(conversationId, principal, threadId);
        if (!caller.isEmpty()) {
            threadCallers.putIfAbsent(threadId, caller);
        }
    }

    /** The conversation and principal of the thread, or null when its thread_start named none. Visible for testing. */
    Caller callerFor(String threadId) {
        return threadCallers.get(threadId);
    }

    /** The principal that asked the thread, or null when it named none. */
    private Principal principalFor(String threadId) {
        Caller caller = callerFor(threadId);
        return caller == null ? null : caller.principal();
    }

    /** The requester of the thread, or null when its client sent none. Visible for testing. */
    Requester requesterFor(String threadId) {
        return threadRequesters.get(threadId);
    }

    private void extractTechnologies(JsonNode meta, String threadId) {
        if (!meta.has("technologies")) {
            return;
        }
        var techs = new ArrayList<String>();
        meta.get("technologies").forEach(n -> techs.add(n.asText()));
        threadTechnologies.put(threadId, techs);
    }

    /**
     * Extract the coordinator-selected skill names from advisory_ready metadata.
     * Stored per thread so the mulling phase can load the bodies on demand.
     * Only stored once per thread (first advisory_ready wins; follow-up advisory
     * messages use the same skills as the original).
     */
    private void extractSelectedSkills(JsonNode meta, String threadId) {
        if (!meta.has("selectedSkills") || threadSelectedSkills.containsKey(threadId)) {
            return;
        }
        var skillsNode = meta.get("selectedSkills");
        if (!skillsNode.isArray() || skillsNode.isEmpty()) {
            return;
        }
        var names = new ArrayList<String>();
        skillsNode.forEach(n -> names.add(n.asText()));
        threadSelectedSkills.put(threadId, names);
        log.info("Thread {} has {} selected skill(s): {}", threadId, names.size(), names);
    }

    private void extractConversationContext(JsonNode meta, String threadId) {
        if (!meta.has("conversationContext") || threadConversationContext.containsKey(threadId)) {
            return;
        }
        var contextNode = meta.get("conversationContext");
        if (!contextNode.isArray() || contextNode.isEmpty()) {
            return;
        }
        var contextList = new ArrayList<Map<String, String>>();
        for (var item : contextNode) {
            var turn = new HashMap<String, String>();
            if (item.has(FIELD_QUERY)) turn.put(FIELD_QUERY, item.get(FIELD_QUERY).asText());
            if (item.has(FIELD_RESPONSE)) turn.put(FIELD_RESPONSE, item.get(FIELD_RESPONSE).asText());
            contextList.add(turn);
        }
        threadConversationContext.put(threadId, contextList);
        log.info("Thread {} has {} prior conversation turns for context",
                threadId, contextList.size());
    }

    /**
     * The triage prompt: the config template with the agent's identity and the tools the thread's
     * caller may use. Built for each call, never kept between calls: the tool names are one person's, and a
     * prompt shared across threads would put one person's tool names in another person's triage.
     */
    String buildTriagePrompt(String threadId) {
        var toolNames = chatService.getToolNames(callerFor(threadId));
        String toolList = toolNames.isEmpty() ? "(none)" : String.join(", ", toolNames);
        String description = properties.agentDescription();
        if (description == null || description.isEmpty()) {
            description = "(no description)";
        }

        // Advisory technologies are per-thread
        var technologies = threadTechnologies.get(threadId);
        String techList = (technologies != null && !technologies.isEmpty())
                ? String.join(", ", technologies) : "(not yet determined)";

        // A triage prompt the crew sets in the agent's configuration uses {name} placeholders; without
        // one, the words are the prompt file evaluation-triage.md.
        var configured = properties.discuss().triagePrompt();
        if (configured.isPresent()) {
            return configured.get()
                    .replace("{agent_name}", properties.agentName())
                    .replace("{agent_description}", description)
                    .replace("{tool_names}", toolList)
                    .replace("{advisory_technologies}", techList);
        }
        return PromptFiles.render(TRIAGE_FILE, Map.of("agent_name", properties.agentName(),
                "agent_description", description, "tool_names", toolList, "advisory_technologies", techList));
    }

    /** The prompt file of what an agent is asked to decide whether it can contribute. */
    static final String TRIAGE_FILE = "evaluation-triage.md";

    /**
     * Two-phase evaluation: triage (lightweight model) then mulling (full model).
     *
     * Phase 1 — Triage: Quick "should I contribute?" on the smaller model.
     *   Most agents stand aside here, saving the larger model for agents that matter.
     *
     * Phase 2 — Mulling: Full inference with tools on the larger model.
     *   Only runs for agents that passed triage.
     */
    private void evaluateAndRespond(String subject, String threadId, String conversation,
                                    boolean explicitlySelected) {
        evaluateSelected(subject, threadId, conversation, explicitlySelected);
    }

    /** The work of one turn; it may throw, and {@link #runTurn} turns that into the turn's failure. */
    @FunctionalInterface
    interface TurnBody {
        void run() throws java.io.IOException;
    }

    /**
     * Runs one turn of this agent on a thread: evaluation, ratification or recheck. A turn sends
     * one terminal signal; when the body throws before it did, {@code onFailure} sends the failure.
     * Whatever the outcome, the turn's bookkeeping ends here: a plan made at selection that the
     * first call did not use is released, and the triage call's model is forgotten.
     */
    private void runTurn(String threadId, String stage, TurnBody body,
                         java.util.function.Consumer<Exception> onFailure) {
        // Several reading turns of one thread run at once: each has its own entry.
        String turn = conversationFor(threadId);
        evaluations.put(turn, false);
        try {
            body.run();
        } catch (TurnStoppedException e) {
            logStoppedTurn(threadId);
        } catch (Exception e) {
            log.warn("{} of thread {} by {} failed: {}", stage, threadId, properties.agentName(), LogContent.reason(e));
            if (!Boolean.TRUE.equals(evaluations.get(turn))) {
                onFailure.accept(e);
            }
        } finally {
            evaluations.remove(turn);
            chatService.releasePlan(threadId);
            triageUses.remove(turn);
        }
    }

    /**
     * The agent is on the roster of the coordinator's draft: it checks the draft against what it
     * found, with its tools, and publishes agree, concern or block for {@code round}. A call that
     * fails, or a reply that opens with no verdict, is published as a failure: silence and a
     * reply nobody can read are never consent.
     */
    // Visible for testing
    void ratifyAndRespond(String subject, String threadId, String conversation, int round, String draftId) {
        if (closedThreads.contains(threadId)) {
            return;
        }
        Stopwatch startMs = Stopwatch.start();
        runTurn(threadId, "Ratification round " + round, () -> {
            var heartbeat = startHeartbeat(subject, threadId);
            try {
                var result = runMullingInference(conversation + "\n\n" + RatifyText.ratifierInstruction(
                        chatService.systemPromptMentions(RatifyText.MODULE_SENTINEL)), threadId,
                        new ThreadCapacityWait(subject, threadId));
                publishRatification(subject, threadId, round, draftId, result, startMs);
            } finally {
                heartbeat.cancel(false);
            }
        }, e -> publishRatifyFailure(subject, threadId, round, draftId, e, startMs));
    }

    /** Publishes the verdict in the model's reply, or a failure when the reply holds none. */
    private void publishRatification(String subject, String threadId, int round, String draftId,
                                     ChatService.ChatResult result, Stopwatch startMs) {
        var reply = RatifyReply.parse(result == null ? null : result.response());
        long inTok = result != null ? result.inputTokens() : 0;
        long outTok = result != null ? result.outputTokens() : 0;
        var timing = new SignalTiming(startMs.elapsedMs(), startMs.startedAtMs(), inTok, outTok);
        var meta = new HashMap<String, Object>(findingMetadata(result));
        meta.put(RatifyText.FIELD_RATIFIES, round);
        meta.put(RatifyText.FIELD_DRAFT_ID, draftId);
        String gpuLabel = jitGpuLabelOr(result, NOT_PLACED);
        if (reply == null) {
            meta.put(MetaKeys.FAILURE_TYPE, "no_verdict");
            publishSignal(subject, threadId, SIGNAL_FAILURE,
                    "The reply to the draft opened with no verdict (AGREE, CONCERN or BLOCK).", timing, gpuLabel, meta);
            return;
        }
        publishSignal(subject, threadId, reply.kind().signal(), reply.text(), timing, gpuLabel, meta);
    }

    private void publishRatifyFailure(String subject, String threadId, int round, String draftId, Exception e,
                                      Stopwatch startMs) {
        String message = e.getMessage() != null ? e.getMessage() : e.getClass().getName();
        var meta = new HashMap<String, Object>();
        meta.put(RatifyText.FIELD_RATIFIES, round);
        meta.put(RatifyText.FIELD_DRAFT_ID, draftId);
        meta.put(MetaKeys.FAILURE_TYPE, classifyException(e.getClass().getName(), message));
        meta.put(MetaKeys.LAST_ERROR, truncate(message, ERROR_DETAIL_CHARS));
        publishSignal(subject, threadId, SIGNAL_FAILURE, "Ratification failed: " + truncate(message, FAILURE_CONTENT_CHARS),
                SignalTiming.of(startMs.elapsedMs(), startMs.startedAtMs()), NOT_PLACED, meta);
    }

    /**
     * The coordinator selected this agent: plan its first mulling call now so a
     * needed model load overlaps triage and prompt building.
     */
    // Visible for testing
    void commitToThread(String threadId, String conversation) {
        long selectedAtMs = System.currentTimeMillis();
        planner.submit(() -> {
            try {
                chatService.commitToThread(threadId, selectedAtMs, conversation);
            } catch (Exception e) {
                log.warn("Planning the first call for thread {} failed: {}", threadId, LogContent.reason(e));
            }
        });
    }

    // Visible for testing
    void evaluateSelected(String subject, String threadId, String conversation,
                          boolean explicitlySelected) {
        // Like a failed triage or mulling call: a failure signal with its cause, not a stand-aside.
        runTurn(threadId, "Evaluation", () -> evaluate(subject, threadId, conversation, explicitlySelected),
                e -> publishExceptionAsFailure(subject, threadId, e, "Evaluation", 0L, Stopwatch.start(),
                        NOT_PLACED));
    }

    /** The evaluation turn: triage, then the full tool-calling evaluation when the agent goes on. */
    private void evaluate(String subject, String threadId, String conversation, boolean explicitlySelected) {
        if (closedThreads.contains(threadId)) {
            log.debug("Thread {} closed before evaluation — {} standing aside", threadId, properties.agentName());
            publishSignal(subject, threadId, SIGNAL_STAND_ASIDE, "", SignalTiming.NONE, "none");
            return;
        }

        commitToThread(threadId, conversation);
        if (explicitlySelected) {
            // The coordinator named this agent, so triage could only confirm it: a selected agent
            // never stands aside after it. The turn goes straight to the call the plan at selection made.
            runMullingPhase(subject, threadId, conversation, 0L, Stopwatch.start());
            return;
        }
        String triageGpuLabel = AcceleratorLabels.fromEndpoint(chatService.getTriageEndpoint());
        publishSignal(subject, threadId, "triaging", "Queued for triage assessment",
                SignalTiming.of(0, System.currentTimeMillis()), NOT_PLACED, plannedTriageModel());

        Stopwatch triageStartMs = Stopwatch.start();
        ChatService.SimpleLlmResult triage;
        // An agent queued for an accelerator is alive: it says so, so the coordinator does not
        // fail it at the triage deadline while it waits its turn.
        var heartbeat = startHeartbeat(subject, threadId);
        try {
            triage = runTriage(subject, threadId, conversation, triageGpuLabel, triageStartMs);
        } finally {
            heartbeat.cancel(false);
        }
        if (triage == null) return;
        var outcome = TriageOutcome.of(triage, SignalTiming.of(triageStartMs.elapsedMs(),
                triageStartMs.startedAtMs()), triageGpuLabel);

        if (standsAsideAfterTriage(subject, threadId, outcome)) return;

        if (triage.modelUse() != null) {
            triageUses.put(conversationFor(threadId), triage.modelUse());
        }
        runMullingPhase(subject, threadId, conversation, outcome.timing().inferenceMs(), triageStartMs);
    }

    /**
     * The model the triage call is planned to run on, for the signals sent before
     * it ran or when it did not complete; null when unknown.
     */
    private Map<String, Object> plannedTriageModel() {
        String model = chatService.getTriageModelId();
        return model == null || model.isEmpty() ? null : Map.of(ModelAttribution.FIELD_MODEL_NAME, model);
    }

    /**
     * Run the triage call; the result names the model and server it ran on. Null,
     * after publishing the stand-aside, when the call could not be placed or failed.
     */
    // Visible for testing
    ChatService.SimpleLlmResult runTriage(String subject, String threadId, String conversation,
                                          String triageGpuLabel, Stopwatch triageStartMs) {
        try {
            String triagePrompt = TurnContext.appendTo(buildTriagePrompt(threadId),
                    chatService.turnContextLine(requesterFor(threadId), principalFor(threadId)));
            return chatService.triageChatWithTokens(triagePrompt, conversation);
        } catch (ai.kubemoot.agent.modelserver.NoFitException nfe) {
            // The triage call could not be placed: the same capacity stand-aside as a
            // mulling call, with its reason, so the coordinator can name the cluster.
            handleNoFit(subject, threadId, nfe, 0L, triageStartMs, triageStartMs, triageGpuLabel);
            return null;
        } catch (Exception e) {
            // A failed call is a failure signal with its cause, never a stand-aside: standing
            // aside says "nothing to add", and the coordinator could not tell a crew whose
            // models are down from a question no agent covers.
            long triageMs = triageStartMs.elapsedMs();
            log.warn("Triage failed for {} on thread {} ({}ms): {}",
                    properties.agentName(), threadId, triageMs, LogContent.reason(e));
            publishExceptionAsFailure(subject, threadId, e, "Triage", triageMs, triageStartMs, triageGpuLabel);
            return null;
        }
    }

    /**
     * A completed triage call: its reply, its timing, and where it ran (the server
     * label for gpuLabel and the model metadata from {@link ModelAttribution}).
     */
    record TriageOutcome(String text, SignalTiming timing, String gpuLabel, Map<String, Object> ranOn) {
        static TriageOutcome of(ChatService.SimpleLlmResult triage, SignalTiming timing, String fallbackGpu) {
            String text = triage.text() == null ? "" : triage.text();
            var use = triage.modelUse() == null ? List.<ai.kubemoot.agent.chat.ModelUse>of()
                    : List.of(triage.modelUse());
            return new TriageOutcome(text, timing, ModelAttribution.acceleratorLabel(use, fallbackGpu),
                    ModelAttribution.of(use));
        }

        boolean nothingToAdd() {
            return text.contains(NOTHING_TO_ADD);
        }
    }

    /**
     * Publish the stand-aside, naming where triage ran, when the thread closed
     * during triage or the agent has nothing to add; true when it did.
     */
    private boolean standsAsideAfterTriage(String subject, String threadId, TriageOutcome outcome) {
        if (closedThreads.contains(threadId)) {
            log.info("Thread {} closed during triage - {} standing aside", threadId, properties.agentName());
        } else if (outcome.nothingToAdd()) {
            log.debug("Agent {} standing aside after triage for thread {} ({}ms)",
                    properties.agentName(), threadId, outcome.timing().inferenceMs());
        } else {
            return false;
        }
        publishSignal(subject, threadId, SIGNAL_STAND_ASIDE, "", outcome.timing(), outcome.gpuLabel(),
                outcome.ranOn());
        return true;
    }

    private void runMullingPhase(String subject, String threadId, String conversation,
                                  long triageMs, Stopwatch triageStartMs) {
        // The coordinator already judged this agent relevant, so it always runs
        // the full tool-calling evaluation on the primary GPU.
        String mullingGpuLabel = AcceleratorLabels.fromEndpoint(ModelBinding.staticEndpoint(properties));

        publishSignal(subject, threadId, SIGNAL_EVALUATING, "Running tool-calling evaluation",
                SignalTiming.of(triageMs, triageStartMs.startedAtMs()), NOT_PLACED);
        log.info("Agent {} passed triage ({}ms), running full evaluation for thread {} (accelerator={})",
                properties.agentName(), triageMs, threadId, mullingGpuLabel);

        var heartbeat = startHeartbeat(subject, threadId);

        Stopwatch mullingStartMs = Stopwatch.start();
        ChatService.ChatResult result = null;
        SignalCall verdict = null;
        boolean failed = false;
        try (var signalScope = SignalScope.bind(readingTask.get() == null ? declaredSignals : null)) {
            result = runMullingInference(conversation, threadId,
                    new ThreadCapacityWait(subject, threadId));
            verdict = signalScope.call().orElse(null);
        } catch (Exception e) {
            failed = true;
            handleMullingFailure(subject, threadId, e, triageMs, triageStartMs, mullingStartMs, mullingGpuLabel);
        } finally {
            heartbeat.cancel(false);
        }
        if (failed) {
            return;
        }
        long mullingMs = mullingStartMs.elapsedMs();
        long totalMs = triageMs + mullingMs;
        long inTok = result != null ? result.inputTokens() : 0;
        long outTok = result != null ? result.outputTokens() : 0;
        metrics.recordAgentInference(java.time.Duration.ofMillis(totalMs));
        metrics.recordTokens(inTok, outTok);

        classifyAndPublishResult(subject, threadId, result,
                new SignalTiming(totalMs, triageStartMs.startedAtMs(), inTok, outTok), mullingGpuLabel, verdict);
    }

    /**
     * A turn of the clarifying-question round. Asked to recheck, the agent runs its assessment
     * again with its tools and its signals carry the question's id, so its revised finding
     * replaces its earlier one. Answered, the asker checks the revised finding and signals again.
     * Neither turn triages: the coordinator addressed the agent by name.
     */
    // Visible for testing
    void recheckAndRespond(String subject, PendingEvaluation evaluation) {
        String threadId = evaluation.threadId();
        if (closedThreads.contains(threadId)) {
            return;
        }
        var recheck = evaluation.recheck();
        boolean asked = RecheckText.MSG_QUESTION_ASKED.equals(evaluation.trigger());
        if (asked && !recheck.questionId().isEmpty()) {
            answering.set(recheck.questionId());
        }
        Stopwatch startMs = Stopwatch.start();
        try (var ignored = RecheckScope.bind()) {
            // The instruction is a prompt file, read inside the turn: a file that is missing ends the
            // turn as a failure signal, never as a turn that waits for an answer nobody sends.
            runTurn(threadId, "Recheck",
                    () -> runMullingPhase(subject, threadId,
                            evaluation.conversation() + "\n\n" + recheckInstruction(recheck, asked), 0L, startMs),
                    e -> publishExceptionAsFailure(subject, threadId, e, "Recheck", 0L, startMs, NOT_PLACED));
        } finally {
            answering.remove();
        }
    }

    /**
     * A second brief: the agent gathers again with its tools, its memory of the thread and the results its
     * earlier calls stored. It does not triage: the coordinator addressed it by name.
     */
    // Visible for testing
    void gatherAgain(String subject, PendingEvaluation evaluation) {
        String threadId = evaluation.threadId();
        if (closedThreads.contains(threadId)) {
            return;
        }
        Stopwatch startMs = Stopwatch.start();
        try (var ignored = RecheckScope.bind()) {
            runTurn(threadId, "Second brief",
                    () -> runMullingPhase(subject, threadId, evaluation.conversation(), 0L, startMs),
                    e -> publishExceptionAsFailure(subject, threadId, e, "Second brief", 0L, startMs, NOT_PLACED));
        }
    }

    /**
     * A reading turn: a fresh conversation that holds the task alone. The calls that read stored data are
     * noted, and the agent's signal says which task it answers and which keys it read. No signal tool is
     * offered: the reply is an ordinary finding, so a reader cannot leave its task waiting on a question.
     */
    // Visible for testing
    void readAndRespond(String subject, PendingEvaluation evaluation) {
        String threadId = evaluation.threadId();
        if (closedThreads.contains(threadId)) {
            return;
        }
        readingTask.set(evaluation.readingTask());
        Stopwatch startMs = Stopwatch.start();
        try (var scope = ReadingScope.bind()) {
            readingScope.set(scope);
            runTurn(threadId, "Reading",
                    () -> runMullingPhase(subject, threadId, evaluation.conversation(), 0L, startMs),
                    e -> publishExceptionAsFailure(subject, threadId, e, "Reading", 0L, startMs, NOT_PLACED));
        } finally {
            chatService.clearConversation(conversationFor(threadId));
            readingTask.remove();
            readingScope.remove();
        }
    }

    /** The model conversation of the turn: the thread's, or one of its own for a reading task. */
    private String conversationFor(String threadId) {
        String task = readingTask.get();
        return task == null ? threadId : threadId + TASK_MARK + task;
    }

    private static String recheckInstruction(Recheck recheck, boolean asked) {
        if (!asked) {
            return RecheckText.answeredInstruction(recheck.answeredBy());
        }
        return recheck.reengaged() ? RecheckText.reengagedInstruction(recheck.askedBy())
                : RecheckText.recheckInstruction(recheck.askedBy());
    }

    private void logStoppedTurn(String threadId) {
        log.info("Thread {} ended while {} was working; the turn stops and publishes nothing", threadId,
                properties.agentName());
    }

    private void handleMullingFailure(String subject, String threadId, Exception failure,
                                      long triageMs, Stopwatch triageStartMs, Stopwatch mullingStartMs, String mullingGpuLabel) {
        if (failure instanceof TurnStoppedException) {
            logStoppedTurn(threadId);
        } else if (failure instanceof ToolCallFailure tcf) {
            handleToolCallFailure(subject, threadId, tcf, triageMs, triageStartMs, mullingStartMs, mullingGpuLabel);
        } else if (failure instanceof ai.kubemoot.agent.modelserver.NoFitException nfe) {
            handleNoFit(subject, threadId, nfe, triageMs, triageStartMs, mullingStartMs, mullingGpuLabel);
        } else {
            handleMullingException(subject, threadId, failure, triageMs, triageStartMs, mullingStartMs,
                    mullingGpuLabel);
        }
    }

    /**
     * Bounded tool-retry exhaustion. Publish a first-class failure
     * signal with cause metadata instead of silently retrying or
     * synthesising a stand_aside that conflates infrastructure
     * failure with the agent choosing not to weigh in. The
     * coordinator's settle logic treats failure like stand_aside
     * (don't wait) but counts it separately for gap detection.
     */
    private void handleToolCallFailure(String subject, String threadId, ToolCallFailure tcf,
                                       long triageMs, Stopwatch triageStartMs, Stopwatch mullingStartMs, String mullingGpuLabel) {
        long mullingMs = mullingStartMs.elapsedMs();
        long totalMs = triageMs + mullingMs;
        publishFailure(subject, threadId, tcf, totalMs, triageStartMs, mullingGpuLabel);
    }

    /**
     * No accelerator could run this call. Publish stand_aside carrying
     * {@code metadata.reason} ({@code accelerator-busy}: every accelerator that could hold the
     * model stayed busy until the thread ended or the capacity wait reached its
     * safety limit; {@code model-too-large}: no accelerator can ever hold it;
     * {@code prompt-too-large}: the prompt exceeds every server's context) and
     * {@code metadata.model}, so the coordinator and the dashboard can say the
     * cluster, not the crew design, kept this agent out. Distinct from a
     * triage-time stand-aside (nothing to add) and from a failure (something
     * broke during the call).
     */
    private void handleNoFit(String subject, String threadId, ai.kubemoot.agent.modelserver.NoFitException nfe,
                             long triageMs, Stopwatch triageStartMs, Stopwatch mullingStartMs, String mullingGpuLabel) {
        long mullingMs = mullingStartMs.elapsedMs();
        long totalMs = triageMs + mullingMs;
        log.info("Agent {} stand-aside ({}) on thread {}: {}",
                properties.agentName(), nfe.reason(), threadId, nfe.predictorReason());
        publishSignal(subject, threadId, SIGNAL_STAND_ASIDE, noFitContent(nfe),
                SignalTiming.of(totalMs, triageStartMs.startedAtMs()), mullingGpuLabel, noFitMetadata(nfe));
    }

    // Visible for testing
    static String noFitContent(ai.kubemoot.agent.modelserver.NoFitException nfe) {
        if (ai.kubemoot.agent.modelserver.NoFitException.REASON_MODEL_TOO_LARGE.equals(nfe.reason())) {
            return "No accelerator in this cluster can hold the model " + nfe.model();
        }
        if (ai.kubemoot.agent.modelserver.NoFitException.REASON_PROMPT_TOO_LARGE.equals(nfe.reason())) {
            return "The prompt is larger than the context window any accelerator gives " + nfe.model();
        }
        return "Could not get an accelerator: every accelerator that can hold " + nfe.model() + " was busy";
    }

    // Visible for testing
    static Map<String, Object> noFitMetadata(ai.kubemoot.agent.modelserver.NoFitException nfe) {
        return Map.of("reason", nfe.reason(),
                FIELD_MODEL, nfe.model(),
                "predictorReason", nfe.predictorReason() == null ? "" : nfe.predictorReason());
    }

    /** Runs and forgets every capacity-wait wake-up registered for the thread. */
    private void wakeThreadEnd(String threadId) {
        chatService.releasePlan(threadId);
        List<Runnable> wakers = threadEndWakers.remove(threadId);
        if (wakers != null) {
            wakers.forEach(Runnable::run);
        }
    }

    /**
     * The subscriber's side of an accelerator capacity wait for one thread: the wait ends
     * with the thread, {@code waiting} is published when it starts, and
     * {@code evaluating} is published again when capacity arrives.
     */
    final class ThreadCapacityWait implements ai.kubemoot.agent.modelserver.CapacityWait {
        private final String subject;
        private final String threadId;

        ThreadCapacityWait(String subject, String threadId) {
            this.subject = subject;
            this.threadId = threadId;
        }

        @Override
        public boolean threadEnded() {
            return closedThreads.contains(threadId);
        }

        @Override
        public void onWaiting(String model) {
            publishSignal(subject, threadId, SIGNAL_WAITING, "Waiting for an accelerator with room for " + model,
                    SignalTiming.of(0, System.currentTimeMillis()), NOT_PLACED,
                    Map.of(FIELD_MODEL, model, "reason", ai.kubemoot.agent.modelserver.NoFitException.REASON_ACCELERATOR_BUSY));
        }

        @Override
        public void onCapacity(String model) {
            publishSignal(subject, threadId, SIGNAL_EVALUATING, "Running tool-calling evaluation",
                    SignalTiming.of(0, System.currentTimeMillis()), NOT_PLACED, Map.of(FIELD_MODEL, model));
        }

        @Override
        public void wakeOnEnd(Runnable wake) {
            threadEndWakers.compute(threadId, (id, wakers) -> {
                var all = wakers == null ? new CopyOnWriteArrayList<Runnable>() : wakers;
                all.add(wake);
                return all;
            });
            if (closedThreads.contains(threadId)) {
                wakeThreadEnd(threadId);
            }
        }
    }

    /**
     * FIX #2 of three: widen the failure-signal coverage to ANY
     * unexpected exception during mulling (HTTP timeout from the
     * Ollama POST, RESTEasy ProcessingException, OOM, NATS hiccup,
     * GraalVM native runtime issues, etc.) — not just
     * ToolCallFailure. Previously these exceptions bubbled past
     * this catch into evaluateAndRespond's generic catch which
     * published `stand_aside`, conflating "agent gave up" with
     * "agent couldn't complete due to infrastructure failure".
     * Now they surface as proper `failure` signals with cause
     * metadata so the dashboard timeline, coordinator gap
     * detection, and operator can see the real shape of the
     * problem. Observed concretely 2026-05-25 on k8s-metrics'
     * Ollama timeout: 6 min retry storm → generic stand_aside
     * → coordinator wait → discussion stuck.
     */
    private void handleMullingException(String subject, String threadId, Exception other,
                                        long triageMs, Stopwatch triageStartMs, Stopwatch mullingStartMs, String mullingGpuLabel) {
        long mullingMs = mullingStartMs.elapsedMs();
        long totalMs = triageMs + mullingMs;
        publishExceptionAsFailure(subject, threadId, other, "Mulling", totalMs, triageStartMs, mullingGpuLabel);
    }

    /**
     * Build metadata Map carrying the JIT-selected server name when
     * present, otherwise empty. Per-Call Server Attribution (Card #4
     * of [[Epic - JIT GPU Scheduling]]): surfaces which server actually
     * served THIS inference call so the dashboard timeline can show real
     * per-call GPU usage instead of the static reconcile-time label.
     * Empty result skips the field entirely (omitempty-equivalent).
     */
    // Visible for testing
    static Map<String, Object> serverAttribution(ChatService.ChatResult result) {
        var last = result == null ? null : result.lastModelUse();
        if (last == null || last.server().isEmpty()) {
            return null;
        }
        // pickReason carries the predictor's reasoning (e.g. "warm, slot 1/2 |
        // SR=0.92 over 23 samples, EMA latency 4200ms") so the dashboard shows WHY
        // the selector picked this server; server and model name where the
        // final call ran, the same place modelName and modelsUsed report.
        var meta = new HashMap<String, Object>();
        meta.put("server", last.server());
        if (!last.model().isEmpty()) {
            meta.put(FIELD_MODEL, last.model());
        }
        if (result.pickReason() != null && !result.pickReason().isEmpty()) {
            meta.put("pickReason", result.pickReason());
        }
        if (result.evicted() != null && !result.evicted().isEmpty()) {
            meta.put("evicted", result.evicted());
        }
        return meta;
    }

    /**
     * Map an unexpected mulling exception to a failureType bucket the dashboard and
     * GapDetector understand. Ollama timeouts surface through Vert.x as a
     * ProcessingException with a "timeout period of X" message; an engine that rejects
     * a prompt larger than its window (vLLM answers HTTP 400 "maximum context length")
     * is the same failure the context guard reports as context_exceeded, and wins over a
     * timeout match because it names the cause. Only exceptions from the model call reach
     * this method: a failed tool call comes back as an error result string, never thrown.
     */
    // Visible for testing
    static String classifyException(String exceptionClass, String message) {
        if (ContextRejection.matches(message)) {
            return "context_exceeded";
        }
        var cause = FailureCause.classify(message);
        if (cause.isPresent()) {
            return cause.get().id();
        }
        if (message.contains("timeout period of") || message.contains("Timed out")
                || exceptionClass.contains("Timeout")) {
            return "model_timeout";
        }
        if (exceptionClass.contains("OutOfMemory")) {
            return "model_oom";
        }
        return "internal_exception";
    }

    /**
     * Publish a {@link #SIGNAL_FAILURE} signal for an unexpected
     * exception thrown during mulling — HTTP timeout (Ollama call
     * exceeded its window), processing exception, OOM, etc. Distinct
     * from {@link #publishFailure(String, String, ToolCallFailure, long, long, String)}
     * which handles the well-typed ToolCallFailure path: here the
     * cause comes from arbitrary downstream exceptions that we still
     * want to surface as first-class consensus failures rather than
     * letting them collapse to a generic stand_aside.
     *
     * Failure-type classification heuristic uses the exception's class
     * and message to map to a known failureType bucket the dashboard /
     * GapDetector understand. Unknown exceptions get "internal_exception".
     */
    private void publishExceptionAsFailure(String subject, String threadId, Exception e, String stage,
                                           long totalMs, Stopwatch triageStartMs, String gpuLabel) {
        String exceptionClass = e.getClass().getName();
        String message = e.getMessage() != null ? e.getMessage() : exceptionClass;
        String failureType = classifyException(exceptionClass, message);
        var meta = new HashMap<String, Object>();
        meta.put(MetaKeys.FAILURE_TYPE, failureType);
        meta.put("exceptionClass", exceptionClass);
        meta.put(MetaKeys.LAST_ERROR, truncate(message, ERROR_DETAIL_CHARS));
        log.warn("Agent {} publishing failure signal for thread {}: {} ({})",
                properties.agentName(), threadId, failureType, LogContent.size(message));
        LogContent.debug(log, "Agent {} failure on thread {}: {}",
                properties.agentName(), threadId, truncate(message, ERROR_LOG_PREVIEW_CHARS));
        publishSignal(subject, threadId, SIGNAL_FAILURE, stage + " failed: " + truncate(message, FAILURE_CONTENT_CHARS),
                SignalTiming.of(totalMs, triageStartMs.startedAtMs()), gpuLabel, meta);
    }

    /**
     * Publish a {@link #SIGNAL_FAILURE} signal carrying structured cause
     * metadata derived from the {@link ToolCallFailure}. Visible inline on
     * the dashboard timeline next to other signals; the coordinator counts
     * it separately from stand_aside so GapDetector can distinguish
     * "no tooler had relevant expertise" from "toolers tried but
     * their tools failed."
     */
    private void publishFailure(String subject, String threadId, ToolCallFailure tcf,
                                long totalMs, Stopwatch triageStartMs, String gpuLabel) {
        var failureMeta = new HashMap<String, Object>();
        failureMeta.put(MetaKeys.FAILURE_TYPE, tcf.failureType().name().toLowerCase());
        if (tcf.toolName() != null) {
            failureMeta.put("failedTool", tcf.toolName());
        }
        failureMeta.put("failureCount", tcf.failureCount());
        if (tcf.closingReport()) {
            failureMeta.put(MetaKeys.CLOSING_REPORT, true);
        }
        if (tcf.lastErrorContent() != null) {
            failureMeta.put(MetaKeys.LAST_ERROR, truncate(tcf.lastErrorContent(), ERROR_DETAIL_CHARS));
        }
        log.warn("Agent {} publishing failure signal for thread {}: {} (tool={}, count={})",
                properties.agentName(), threadId, tcf.failureType(),
                tcf.toolName(), tcf.failureCount());
        publishSignal(subject, threadId, SIGNAL_FAILURE, tcf.postedContent(),
                SignalTiming.of(totalMs, triageStartMs.startedAtMs()), gpuLabel, failureMeta);
    }

    private java.util.concurrent.ScheduledFuture<?> startHeartbeat(String subject, String threadId) {
        // The heartbeat runs on another thread, which has no reading task of its own.
        return startHeartbeat(subject, threadId, runningTask());
    }

    private void publishHeartbeat(String subject, String threadId, Map<String, Object> running) {
        log.info("Publishing discussion heartbeat for {} on thread {}", properties.agentName(), threadId);
        publishSignal(subject, threadId, "heartbeat", "Queued or running inference",
                SignalTiming.NONE, NOT_PLACED, running);
    }

    private java.util.concurrent.ScheduledFuture<?> startHeartbeat(String subject, String threadId,
                                                                   Map<String, Object> running) {
        var heartbeatRef = new java.util.concurrent.atomic.AtomicReference<java.util.concurrent.ScheduledFuture<?>>();
        heartbeatRef.set(scheduler.scheduleAtFixedRate(() -> {
            try {
                if (closedThreads.contains(threadId)) {
                    log.info("Thread {} closed — stopping heartbeat for {}", threadId, properties.agentName());
                    var self = heartbeatRef.get();
                    if (self != null) self.cancel(false);
                    return;
                }
                publishHeartbeat(subject, threadId, running);
            } catch (Exception e) {
                log.warn("Heartbeat publish failed for {} on thread {}: {}", properties.agentName(), threadId, LogContent.reason(e));
            }
        }, heartbeatInitialDelaySeconds, HEARTBEAT_PERIOD_SECONDS, TimeUnit.SECONDS));
        return heartbeatRef.get();
    }

    private ChatService.ChatResult runMullingInference(String conversation, String threadId,
                                                       ai.kubemoot.agent.modelserver.CapacityWait wait) {
        // Pass threadId as discussionThreadId so the LLM sees the discussion
        // context in its system prompt — used by scheduler-advisor (and any
        // future MCP) to thread conversational continuity through tool calls.
        //
        // Skill injection (Chunk 4): when the coordinator selected skills for this
        // thread, prepend their ADL bodies to the conversation so the specialist
        // sees the guidance inline. ZERO guarantee: when no skills were selected
        // (the baseline), skillContext is empty and the message is byte-identical
        // to what it was before skills were introduced.
        String skillContext = skillBodyLoader.load(threadSelectedSkills.get(threadId));
        String message = skillContext.isEmpty() ? conversation : skillContext + conversation;
        var request = new ChatService.ChatRequest(conversationFor(threadId), message, null, threadId,
                retrievalQueryFor(threadId),
                requesterFor(threadId), callerFor(threadId));
        return chatService.directChat(request, false, wait);
    }

    /**
     * The user's own words in a thread, for knowledge retrieval: the question that
     * opened it, followed by the latest human reply when there is one. Null when the
     * thread's question has not been seen, so retrieval falls back to the message.
     */
    // Visible for testing
    String retrievalQueryFor(String threadId) {
        String question = threadQuestions.get(threadId);
        String latestReply = latestHumanReply(threadId);
        if (question == null) {
            return latestReply;
        }
        return latestReply == null ? question : question + "\n" + latestReply;
    }

    private void recordQuestion(String threadId, String question) {
        if (question != null && !question.isBlank()) {
            threadQuestions.putIfAbsent(threadId, question);
        }
    }

    private String latestHumanReply(String threadId) {
        var messages = threadContext.get(threadId);
        String latest = null;
        if (messages != null) {
            for (var msg : messages) {
                if (isHumanReply(msg)) {
                    latest = msg.content;
                }
            }
        }
        return latest;
    }

    private static boolean isHumanReply(ThreadMessage msg) {
        return MSG_REPLY.equals(msg.messageType) && "human".equals(msg.agentName) && !msg.content.isBlank();
    }

    /** The server the evaluation's last call ran on, or the fallback when no pick was made. */
    private static String jitGpuLabelOr(ChatService.ChatResult result, String fallback) {
        return result == null ? fallback : ModelAttribution.acceleratorLabel(result.modelsUsed(), fallback);
    }

    /**
     * The model metadata of the evaluation's calls, and the stored results the discussion does not hold
     * ({@link UnreadResult}) when there are any; empty when there is no result.
     */
    private static Map<String, Object> ranOn(ChatService.ChatResult result) {
        if (result == null) {
            return Map.of();
        }
        var meta = new HashMap<String, Object>(ModelAttribution.of(result.modelsUsed()));
        if (result.tools() != null && !result.tools().unread().isEmpty()) {
            meta.put(UnreadResult.METADATA_KEY, UnreadResult.toMetadata(result.tools().unread()));
        }
        return meta;
    }

    /**
     * The metadata of a finding (agree or concern): where its calls ran
     * ({@link ModelAttribution}) and the scheduler's pick ({@link #serverAttribution}).
     */
    // Visible for testing
    static Map<String, Object> findingMetadata(ChatService.ChatResult result) {
        var meta = new HashMap<String, Object>(ranOn(result));
        var pick = serverAttribution(result);
        if (pick != null) {
            meta.putAll(pick);
        }
        return meta;
    }

    /**
     * True, with the reason logged, when the mulling result cannot be published as a
     * contribution: the thread closed while mulling, or the result has no response.
     */
    private boolean hasNoContributionToPublish(String threadId, ChatService.ChatResult result) {
        if (closedThreads.contains(threadId)) {
            log.info("Thread {} closed during mulling - {} publishing late stand_aside",
                    threadId, properties.agentName());
            return true;
        }
        if (result == null || TurnContribution.join(result.beside(), result.response()).isEmpty()) {
            log.warn("No response from mulling for thread {} - publishing stand_aside", threadId);
            return true;
        }
        return false;
    }

    /** {@link #classifyAndPublishResult(String, String, ChatService.ChatResult, SignalTiming, String, SignalCall)} with no signal call. */
    // Visible for testing
    void classifyAndPublishResult(String subject, String threadId, ChatService.ChatResult result,
                                  SignalTiming timing, String gpuLabel) {
        classifyAndPublishResult(subject, threadId, result, timing, gpuLabel, null);
    }

    /**
     * Publishes the turn's outcome. The verdict is the agent's signal-tool call when it made one;
     * what it wrote beside the call and its closing reply are its finding. Without a call the verdict is read from the reply's opening
     * words, the way it was before the tool existed ({@link #publishFromReplyText}).
     */
    // Visible for testing
    void classifyAndPublishResult(String subject, String threadId, ChatService.ChatResult result,
                                  SignalTiming timing, String gpuLabel, SignalCall verdict) {
        gpuLabel = jitGpuLabelOr(result, gpuLabel);
        var triageUse = triageUses.remove(conversationFor(threadId));
        if (verdict != null && !closedThreads.contains(threadId)) {
            publishVerdict(subject, threadId, result, verdict, timing, gpuLabel, triageUse);
            return;
        }
        if (!declaredSignals.isEmpty()) {
            log.info("Agent {} made no signal call for thread {}; reading the verdict from the reply's opening words",
                    properties.agentName(), threadId);
        }
        publishFromReplyText(subject, threadId, result, timing, gpuLabel, triageUse);
    }

    /** Publishes a signal-tool verdict with the finding it goes with (see {@link SignalVerdicts}). */
    private void publishVerdict(String subject, String threadId, ChatService.ChatResult result, SignalCall verdict,
                                SignalTiming timing, String gpuLabel, ai.kubemoot.agent.chat.ModelUse triageUse) {
        var finding = result == null ? new SignalVerdicts.Finding("", "")
                : new SignalVerdicts.Finding(result.response(), result.files(), result.tools(), result.beside());
        var published = SignalVerdicts.of(verdict, finding, declaredSignals.isTerminal(verdict.kind()),
                declaredSignals.startsRecheck(verdict.kind()));
        var meta = new HashMap<String, Object>(ModelAttribution.withEarlierCall(findingMetadata(result), triageUse));
        meta.putAll(published.metadata());
        log.info("Agent {} signalled {} for thread {}", properties.agentName(), verdict.kind(), threadId);
        publishSignal(subject, threadId, published.signal(), published.content(), timing, gpuLabel, meta);
    }

    /**
     * DEPRECATED: the verdict read from the reply's opening words (NOTHING_TO_ADD, TOOL_GAP:,
     * CONCERN:), else agree. Kept for crews whose archetype declares no signals and for a model
     * that does not call the signal tool.
     */
    private void publishFromReplyText(String subject, String threadId, ChatService.ChatResult result,
                                      SignalTiming timing, String gpuLabel, ai.kubemoot.agent.chat.ModelUse triageUse) {
        // The accelerator label should reflect WHERE this inference actually ran - the
        // JIT-selected server - not the agent's static reconcile-time
        // endpoint. Fall
        // back to the static label when no JIT pick was made (selector unwired
        // / static fallback). See [[Per-Call Server Attribution]].
        var ranOn = ModelAttribution.withEarlierCall(ranOn(result), triageUse);

        if (hasNoContributionToPublish(threadId, result)) {
            publishSignal(subject, threadId, SIGNAL_STAND_ASIDE, "", timing, gpuLabel, ranOn);
            return;
        }

        String content = result.response();

        if (content.contains(NOTHING_TO_ADD)) {
            log.debug("Agent {} standing aside after mulling for thread {}", properties.agentName(), threadId);
            publishSignal(subject, threadId, SIGNAL_STAND_ASIDE, "", timing, gpuLabel, ranOn);
            return;
        }

        if (content.startsWith("TOOL_GAP:")) {
            String toolNeed = content.substring("TOOL_GAP:".length()).trim();
            log.info("Agent {} reported tool gap for thread {}: {}", properties.agentName(), threadId, toolNeed);
            publishSignal(subject, threadId, SIGNAL_CONCERN, toolNeed, timing, gpuLabel,
                    ModelAttribution.withEarlierCall(findingMetadata(result), triageUse));
            return;
        }

        var concern = statedConcern(content);
        if (concern != null) {
            log.info("Agent {} raised a concern for thread {}", properties.agentName(), threadId);
            publishSignal(subject, threadId, SIGNAL_CONCERN,
                    contribution(TurnContribution.leading(concern, result.beside()), result.files()), timing, gpuLabel,
                    ModelAttribution.withEarlierCall(findingMetadata(result), triageUse));
            return;
        }

        publishSignal(subject, threadId, SIGNAL_AGREE,
                contribution(TurnContribution.join(result.beside(), content), result.files()), timing, gpuLabel,
                ModelAttribution.withEarlierCall(findingMetadata(result), triageUse));
    }

    /**
     * The text of a reply that opens with the CONCERN prefix (the claim and its evidence), or null when
     * the reply does not open with it. A reply that only mentions the word later stays an agree.
     */
    // Visible for testing
    static String statedConcern(String content) {
        if (content == null) {
            return null;
        }
        var rest = afterReasoning(content);
        int i = skipStars(rest, 0);
        if (!rest.regionMatches(true, i, CONCERN_WORD, 0, CONCERN_WORD.length())) {
            return null;
        }
        i = skipSpaces(rest, i + CONCERN_WORD.length());
        if (i < rest.length() && rest.charAt(i) == ':') {
            i++;
        } else if (i < rest.length() && rest.charAt(i) == '-' && i + 1 < rest.length()
                && Character.isWhitespace(rest.charAt(i + 1))) {
            i++;
        } else {
            return null;
        }
        var text = rest.substring(skipStars(rest, i)).strip();
        return text.isEmpty() ? null : text;
    }

    /** The reply after leading whitespace and any leading reasoning blocks. */
    private static String afterReasoning(String content) {
        int i = skipSpaces(content, 0);
        while (content.startsWith(THINK_OPEN, i)) {
            int close = content.indexOf(THINK_CLOSE, i + THINK_OPEN.length());
            if (close < 0) {
                break;
            }
            i = skipSpaces(content, close + THINK_CLOSE.length());
        }
        return content.substring(i);
    }

    private static int skipStars(String s, int i) {
        while (i < s.length() && (s.charAt(i) == '*' || Character.isWhitespace(s.charAt(i)))) {
            i++;
        }
        return i;
    }

    private static int skipSpaces(String s, int i) {
        while (i < s.length() && Character.isWhitespace(s.charAt(i))) {
            i++;
        }
        return i;
    }

    /**
     * What an agent posts: its statement, cut at {@link #STATEMENT_MAX_CHARS}, then the description
     * of each file its tool calls stored. The content of a file is never in it.
     */
    // Visible for testing
    static String contribution(String statement, String files) {
        String stated = truncate(statement == null ? "" : statement, STATEMENT_MAX_CHARS);
        if (files == null || files.isBlank()) {
            return stated;
        }
        return stated.isEmpty() ? files : stated + "\n\n" + files;
    }

    // The agent's view of the thread. DiscussionOrchestrator.threadLabel labels the
    // same message types for the coordinator's view in its own format; a new message
    // type gets a label in both tables.
    /** Thread labels for message types that carry no author. */
    private static final Map<String, String> FIXED_THREAD_LABELS = Map.ofEntries(
            Map.entry(MSG_THREAD_START, "User Question"),
            Map.entry(MSG_ADVISORY_READY, "Evaluation Phase Started"),
            Map.entry(MSG_REVIEW_READY, "Review Phase - Other Agents' Responses"),
            Map.entry(RatifyText.MSG_DRAFT, "Draft Answer To Ratify"),
            Map.entry(MSG_REPLY, "User Reply"),
            Map.entry("follow_up", "Facilitator Follow-up"),
            Map.entry(DegradedNotices.MSG_NOTICE, "Notice from Kubemoot"),
            Map.entry("synthesis", "Synthesis"),
            Map.entry(RecheckText.MSG_QUESTION_ASKED, "Clarifying Question"),
            Map.entry(RecheckText.MSG_QUESTION_ANSWERED, "Clarifying Question Answered"));

    /** Thread labels for message types shown with their author as "Label (agent)". */
    private static final Map<String, String> AUTHORED_THREAD_LABELS = Map.of(
            "advisory", "Advisory",
            SIGNAL_AGREE, "Response",
            "contribution", "Response",
            SIGNAL_CONCERN, "Concern",
            SIGNAL_STAND_ASIDE, "Stand Aside",
            "decline", "Stand Aside",
            "proposal", "Proposal",
            SIGNAL_BLOCK, "Block",
            SignalVerdicts.MSG_QUESTION, "Question",
            SignalVerdicts.MSG_DECLARED, "Signal");

    /**
     * The label a thread message gets in the formatted conversation. Unknown types
     * show the raw type with the author.
     */
    static String threadLabel(String messageType, String agentName) {
        if (DiscussionOrchestrator.MSG_PEER_ANSWER.equals(messageType)) {
            return PeerAnswerLabel.agent();
        }
        String fixed = FIXED_THREAD_LABELS.get(messageType);
        if (fixed != null) {
            return fixed;
        }
        return AUTHORED_THREAD_LABELS.getOrDefault(messageType, messageType) + " (" + agentName + ")";
    }

    /** For tests: the reading of claims this agent uses. */
    void useClaims(ClaimsReading reading) {
        claimsWiring.use(reading);
    }

    private String formatThread(List<ThreadMessage> messages, String threadId) {
        // The opening words are the prompt file discussion.md; the conversation context of a
        // follow-up question goes in front of the thread.
        var convContext = threadConversationContext.get(threadId);
        String previous = convContext != null && !convContext.isEmpty()
                ? DiscussionOrchestrator.formatConversationContext(convContext) : "";
        var sb = new StringBuilder(PromptFiles.render("discussion.md", Map.of("thread", threadId, "previous", previous)));
        sb.append("\n\n");

        // Claims that point to their sources: the one reading point of a review (off: the text as sent).
        var claimsOfThread = claimsWiring.reading().of(threadId);
        for (var msg : messages) {
            String label = threadLabel(msg.messageType, msg.agentName);

            sb.append("[").append(label).append("]\n");
            String shown = claimsOfThread.read(msg.agentName, msg.content, msg.evidence);
            if (!shown.isEmpty()) {
                sb.append(shown).append("\n");
            }
            sb.append("\n");
        }
        sb.append(claimsWiring.reading().promptNote());

        return sb.toString();
    }

    /** Inference timing and token counts a signal reports. */
    record SignalTiming(long inferenceMs, long inferenceStartMs, long inputTokens, long outputTokens) {
        static final SignalTiming NONE = new SignalTiming(0, 0, 0, 0);

        static SignalTiming of(long inferenceMs, long inferenceStartMs) {
            return new SignalTiming(inferenceMs, inferenceStartMs, 0, 0);
        }
    }

    /** The metadata a published signal carries: who sent it, on which model and accelerator, its timing, and the question it answers. */
    private Map<String, Object> signalMetadata(String signal, SignalTiming timing, String gpuLabel,
                                               Map<String, Object> extraMetadata) {
        var metadata = new HashMap<String, Object>();
        metadata.put("signal", signal);
        if (SIGNAL_AGREE.equals(signal)) {
            metadata.put("toolsUsed", properties.enabledTools().orElse(List.of()));
        }
        metadata.put("role", properties.discuss().role());
        metadata.put("work", AgentWork.effective(properties.work().orElse(null), properties.discuss().role(),
                properties.discuss().coordinator(), false));
        // The configured model until a call has run; extraMetadata names the
        // model the calls ran on (ModelAttribution) once they have.
        metadata.put(ModelAttribution.FIELD_MODEL_NAME, ModelBinding.modelName(properties.model().model()));
        if (gpuLabel != null && !gpuLabel.isEmpty()) {
            AcceleratorLabels.put(metadata, gpuLabel);
        }
        metadata.put("inferenceMs", timing.inferenceMs());
        metadata.put("inferenceStartMs", timing.inferenceStartMs());
        metadata.put("inputTokens", timing.inputTokens());
        metadata.put("outputTokens", timing.outputTokens());
        metadata.put("totalTokens", timing.inputTokens() + timing.outputTokens());
        if (extraMetadata != null) {
            metadata.putAll(extraMetadata);
        }
        String answers = answering.get();
        if (answers != null && TurnSignals.endsRun(signal)) {
            metadata.put(RecheckText.FIELD_ANSWERS, answers);
        }
        nameReading(signal, metadata);
        return metadata;
    }

    /**
     * On the signal that ends a reading turn: the task it answers and the keys it read. On every other
     * signal of the turn: the task it works on, so that task's deadline moves and no other's.
     */
    private void nameReading(String signal, Map<String, Object> metadata) {
        var scope = readingScope.get();
        if (scope == null) {
            return;
        }
        if (TurnSignals.endsRun(signal)) {
            metadata.put(ReadingRound.FIELD_READING, readingTask.get());
            metadata.put(ReadingRound.FIELD_READ_KEYS, List.copyOf(scope.keys()));
        } else {
            metadata.put(ReadingRound.FIELD_RUNNING, readingTask.get());
        }
    }

    /** What names the reading task of the turn on this thread, for a signal sent from another thread. */
    private Map<String, Object> runningTask() {
        String task = readingTask.get();
        return task == null ? null : Map.of(ReadingRound.FIELD_RUNNING, task);
    }

    private void publishSignal(String originalSubject, String threadId, String signal, String content,
                               SignalTiming timing, String gpuLabel) {
        publishSignal(originalSubject, threadId, signal, content, timing, gpuLabel, null);
    }

    private void publishSignal(String originalSubject, String threadId, String signal, String content,
                               SignalTiming timing, String gpuLabel, Map<String, Object> extraMetadata) {
        try {
            var conn = natsProvider.getConnection();
            if (conn == null) return;

            CrewScope scope = natsProvider.scope();
            String channel = scope.channelOf(originalSubject, "general");

            var metadata = signalMetadata(signal, timing, gpuLabel, extraMetadata);
            noticeIfDegraded(conn, scope, channel, threadId, signal, extraMetadata);

            String contentField = truncate(content == null ? "" : content, CONTENT_MAX_CHARS);

            var message = new java.util.LinkedHashMap<String, Object>();
            message.put(FIELD_MESSAGE_ID, UUID.randomUUID().toString());
            message.put(FIELD_THREAD_ID, threadId);
            message.put(FIELD_AGENT_NAME, properties.agentName());
            message.put(FIELD_MESSAGE_TYPE, signal);
            message.put(FIELD_CONTENT, contentField);
            message.put(FIELD_CHANNEL, channel);
            message.put(FIELD_TIMESTAMP, Instant.now().toString());
            message.put(FIELD_METADATA, metadata);

            String publishSubject = scope.discussSubject(channel, threadId);
            publishTraced(conn, publishSubject, signal, message);
            if (TurnSignals.endsRun(signal)) {
                evaluations.computeIfPresent(conversationFor(threadId), (id, answered) -> true);
            }
            log.info("Published {} signal to {} for thread {}", signal, publishSubject, threadId);

        } catch (Exception e) {
            log.warn("Failed to publish {} signal: {}", signal, LogContent.reason(e));
        }
    }

    /**
     * Puts the notice on the table before the finding of a turn that ran on a model lacking a
     * capability the agent asked for. Only a signal that ends the turn with the calls that ran
     * (it carries {@code modelsUsed}) can say so; a failed notice never stops the signal.
     */
    private void noticeIfDegraded(io.nats.client.Connection conn, CrewScope scope, String channel, String threadId,
                                  String signal, Map<String, Object> extraMetadata) {
        if (extraMetadata == null || !TurnSignals.endsRun(signal)
                || !(extraMetadata.get(ModelAttribution.FIELD_MODEL_NAME) instanceof String model)
                || !extraMetadata.containsKey(ModelAttribution.FIELD_MODELS_USED)) {
            return;
        }
        var unmet = chatService.unmetCapabilitiesOf(model);
        degradedNotices.textFor(threadId, properties.agentName(), model, unmet).ifPresent(text -> {
            try {
                publishNotice(conn, scope, channel, threadId, text, model, unmet);
            } catch (Exception e) {
                degradedNotices.retract(threadId, properties.agentName(), model); // the table was not told: try again next turn
                log.warn("Failed to publish the degraded-model notice: {}", LogContent.reason(e));
            }
        });
    }

    private void publishNotice(io.nats.client.Connection conn, CrewScope scope, String channel, String threadId,
                               String text, String model, List<String> unmet) throws java.io.IOException {
        var message = new java.util.LinkedHashMap<String, Object>();
        message.put(FIELD_MESSAGE_ID, UUID.randomUUID().toString());
        message.put(FIELD_THREAD_ID, threadId);
        message.put(FIELD_AGENT_NAME, DegradedNotices.SENDER);
        message.put(FIELD_MESSAGE_TYPE, DegradedNotices.MSG_NOTICE);
        message.put(FIELD_CONTENT, text);
        message.put(FIELD_CHANNEL, channel);
        message.put(FIELD_TIMESTAMP, Instant.now().toString());
        message.put(FIELD_METADATA, Map.of(DegradedNotices.FIELD_ABOUT, properties.agentName(),
                DegradedNotices.FIELD_UNMET, unmet, ModelAttribution.FIELD_MODEL_NAME, model));
        publishTraced(conn, scope.discussSubject(channel, threadId), DegradedNotices.MSG_NOTICE, message);
        log.info("Agent {} ran on {}, which lacks {}; put a notice on thread {}", properties.agentName(), model,
                unmet, threadId);
    }

    /**
     * Publishes a signal inside a {@code publish <signal>} span, with the span's trace context in
     * the message's {@code traceparent} field and header, as the sidecar does.
     */
    private void publishTraced(io.nats.client.Connection conn, String subject, String signal,
                               Map<String, Object> message) throws java.io.IOException {
        var span = AgentTrace.tracer().spanBuilder("publish " + signal).startSpan();
        try (var ignored = span.makeCurrent()) {
            message.putAll(AgentTrace.bodyFields());
            AgentTrace.publish(conn, subject, mapper.writeValueAsBytes(message));
        } catch (java.io.IOException | RuntimeException e) {
            AgentTrace.fail(span, e);
            throw e;
        } finally {
            span.end();
        }
    }

    /**
     * Check if this agent is excluded by the triage inner circle.
     * Reads innerCircle from the most recent advisory_ready metadata for this thread.
     * Returns true if excluded (caller should stand aside and return).
     * Returns false if included or if no innerCircle is present (backward compat).
     */
    // Visible for testing
    boolean isExcludedByInnerCircle(String data, String threadId) {
        try {
            var msgNode = mapper.readTree(data);
            if (!msgNode.has(FIELD_METADATA)) return false;
            var meta = msgNode.get(FIELD_METADATA);
            if (!meta.has(FIELD_INNER_CIRCLE)) return false;

            var innerCircleNode = meta.get(FIELD_INNER_CIRCLE);
            if (!innerCircleNode.isArray() || innerCircleNode.isEmpty()) return false;

            var innerCircle = new HashSet<String>();
            innerCircleNode.forEach(n -> innerCircle.add(n.asText()));

            if (innerCircle.contains(properties.agentName())) {
                log.info("Thread {} — {} is in subcommittee ({}), proceeding to evaluate",
                        threadId, properties.agentName(), innerCircle);
                return false;
            }

            log.debug("Thread {} — {} not in subcommittee ({}), skipping silently",
                    threadId, properties.agentName(), innerCircle);
            // Don't publish stand_aside — the triage_result message already shows
            // who was selected. Publishing 15+ stand_asides per thread is noise.
            return true;

        } catch (Exception e) {
            log.debug("Failed to check innerCircle for thread {}: {}", threadId, LogContent.reason(e));
            return false; // On error, don't exclude — let the agent participate.
        }
    }

    /**
     * True when the coordinator EXPLICITLY selected this agent: the message carries a
     * NON-EMPTY innerCircle that contains this agent. Such an agent must NOT re-veto
     * itself in triage - the coordinator's reasoning-select (a stronger model over the
     * resumes) already judged it relevant, so a NOTHING_TO_ADD from the lightweight
     * triage model is a false negative; it gathers instead. Distinct from the no-inner
     * circle case (open broadcast), where the triage relevance gate still applies.
     */
    // Visible for testing
    boolean isExplicitlySelected(String data) {
        try {
            var meta = mapper.readTree(data).path(FIELD_METADATA);
            var circle = meta.path(FIELD_INNER_CIRCLE);
            if (!circle.isArray() || circle.isEmpty()) {
                return false;
            }
            for (var n : circle) {
                if (properties.agentName().equals(n.asText())) {
                    return true;
                }
            }
            return false;
        } catch (Exception e) {
            return false;
        }
    }

    private void cleanupOldThreads() {
        if (processedMessages.size() > MAX_PROCESSED_MESSAGES) {
            processedMessages.clear();
        }
        if (threadContext.size() > MAX_THREAD_CONTEXT_ENTRIES) {
            threadContext.clear();
            threadTechnologies.clear();
            threadConversationContext.clear();
            threadSelectedSkills.clear();
            threadQuestions.clear();
            threadRequesters.clear();
            threadCallers.clear();
            threadEndWakers.clear();
        }
    }

    private static String truncate(String text, int maxLen) {
        if (text == null) return "";
        return text.length() > maxLen ? text.substring(0, maxLen) + "..." : text;
    }

    // Visible for testing
    boolean isUsingJetStream() {
        return jetstreamConsumer != null && !jetstreamConsumer.isEmpty();
    }

    /**
     * Test entry-point: feeds a raw NATS message through the same parse and
     * metadata-extraction path as the real dispatcher. Used by skills tests to
     * simulate receiving an advisory_ready without spinning up a real NATS server.
     */
    // Visible for testing
    void handleMessageForTest(String subject, String data) {
        handleMessage(subject, data, Context.current());
    }

    /**
     * Test entry-point: exercises the skill-injection path of runMullingInference
     * without the full evaluateAndRespond lifecycle (no triage, no heartbeat,
     * no signal publish). The ChatService mock captures the message the LLM
     * would receive so tests can assert on skill body injection.
     */
    // Visible for testing
    ChatService.ChatResult runMullingInferenceForTest(String conversation, String threadId) {
        return runMullingInference(conversation, threadId, ai.kubemoot.agent.modelserver.CapacityWait.NONE);
    }

    private record ThreadMessage(String agentName, String messageType, String content, Instant timestamp,
                                 JsonNode evidence) {}
}
