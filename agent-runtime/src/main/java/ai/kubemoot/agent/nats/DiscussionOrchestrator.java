package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.chat.UnreadResult;
import ai.kubemoot.agent.prompt.PromptFiles;
import ai.kubemoot.agent.util.Stopwatch;
import ai.kubemoot.agent.signal.SignalEffect;
import ai.kubemoot.agent.tracing.AgentTrace;
import ai.kubemoot.agent.tracing.DiscussionSpans;
import io.opentelemetry.context.Context;
import ai.kubemoot.agent.logging.LogContent;
import ai.kubemoot.agent.requester.Principal;
import ai.kubemoot.agent.requester.Requester;
import ai.kubemoot.agent.requester.TurnContext;
import ai.kubemoot.agent.chat.ChatService;
import ai.kubemoot.agent.chat.ProtocolText;
import ai.kubemoot.agent.chat.ModelUse;
import ai.kubemoot.agent.chat.ToolListPlaceholder;
import ai.kubemoot.agent.config.AgentProperties;
import ai.kubemoot.agent.modelserver.ModelBinding;
import ai.kubemoot.agent.modelserver.NoModelAvailableException;
import ai.kubemoot.agent.rag.ResumeSearchClient;
import ai.kubemoot.agent.util.AcceleratorLabels;
import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import com.fasterxml.jackson.databind.node.ObjectNode;
import io.nats.client.Connection;
import io.nats.client.Dispatcher;
import io.nats.client.JetStreamApiException;
import io.nats.client.KeyValue;
import io.nats.client.api.KeyValueEntry;
import io.quarkus.runtime.ShutdownEvent;
import io.quarkus.runtime.StartupEvent;
import jakarta.annotation.PreDestroy;
import jakarta.enterprise.context.ApplicationScoped;
import jakarta.inject.Inject;
import jakarta.enterprise.event.Observes;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

import java.io.IOException;
import java.nio.file.Files;
import java.nio.file.Path;
import java.time.Duration;
import java.time.Instant;
import java.nio.file.InvalidPathException;
import java.util.*;
import java.util.concurrent.*;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.concurrent.atomic.AtomicInteger;
import java.util.concurrent.atomic.AtomicLongFieldUpdater;
import java.util.concurrent.atomic.AtomicReference;
import java.util.function.Supplier;

/**
 * Signal-driven discussion facilitator with early phase transitions.
 *
 * Per-thread phase machine: SUBMITTED, ADVISORY, EVALUATING, REVIEW, SYNTHESIZING,
 * CLOSED (plus PAUSED). The authoritative state graph - auto edges (the periodic
 * checker) and event edges (NATS message handlers) - is documented on
 * {@link #buildAutoTransitions()}.
 *
 * Phase 1 (ADVISORY): Generate advisory inline via LLM (~1-2s).
 * Phase 2 (EVALUATING): Toolers respond with tools. Transitions early when
 *          signals settle (quiet after the last signal), or on per-agent deadline.
 * Phase 3 (REVIEW): Skipped for single-agree discussions (no cross-checking needed).
 *          Otherwise waits for its roster to settle.
 * Phase 4 (SYNTHESIZING): LLM synthesizes the final answer. Always runs - tooler
 *          responses contain internal formatting that must be cleaned for end users.
 *
 * Only activated in coordinator agents (KUBEMOOT_DISCUSS_COORDINATOR=true).
 */
@ApplicationScoped
public class DiscussionOrchestrator {

    private static final Logger log = LoggerFactory.getLogger(DiscussionOrchestrator.class);
    private static final String PHASE_DIRECT = "direct";
    /** What an operator should check when toolers could not complete; for the log, never for an answer. */
    static final String OPERATOR_GUIDANCE = "Check the failing MCP servers and the model servers;"
            + " the discussion timeline in the dashboard shows each failure's cause.";
    private static final ObjectMapper mapper = new ObjectMapper();

    // JSON field name constants (used in NATS message construction/parsing)
    private static final String FIELD_MESSAGE_ID = "messageId";
    private static final String FIELD_THREAD_ID = "threadId";
    private static final String FIELD_AGENT_NAME = "agentName";
    private static final String FIELD_MESSAGE_TYPE = "messageType";
    private static final String FIELD_CONTENT = "content";
    private static final String FIELD_CHANNEL = "channel";
    private static final String FIELD_TIMESTAMP = "timestamp";
    private static final String FIELD_METADATA = "metadata";
    private static final String FIELD_OUTCOME = "outcome";
    /** The answer's metadata naming the infrastructure cause no agent could answer for (see {@link FailureCause}). */
    static final String FIELD_FAILURE_CAUSE = "failureCause";
    /** The outcome of a thread closed because every agent failed for the same infrastructure cause. */
    static final String OUTCOME_INFRASTRUCTURE = CoordinatorWire.INFRASTRUCTURE;
    /** The outcome of a thread closed with the fallback answer, because synthesis failed or nobody contributed. */
    static final String OUTCOME_FALLBACK = "fallback";
    /** The outcome of a thread closed at the hard ceiling with a draft or findings. */
    private static final String OUTCOME_CEILING = "ceiling";
    /** The answer's metadata saying it is no answer because no lookup gave data: the gates judge it. */
    private static final String FIELD_NO_DATA = "noData";
    /** Between what could not be answered and the findings shown with it. */
    private static final String FOUND_LEAD = "\n\nWhat was found while working on it:\n\n";

    // Message type constants
    static final String MSG_ADVISORY = "advisory";
    static final String MSG_STAND_ASIDE = "stand_aside";
    static final String MSG_AGREE = "agree";
    static final String MSG_CONTRIBUTION = "contribution";
    static final String MSG_CONCERN = "concern";
    static final String MSG_DECLINE = "decline";
    static final String MSG_BLOCK = "block";
    static final String LABEL_BLOCK = "BLOCK";
    static final String LABEL_FAILURE = "FAILURE";
    /**
     * First-class consensus signal for infrastructure failure during agent
     * evaluation (MCP tool timeout exhaustion, model OOM, tool-loop iteration
     * limit). Coordinator settle logic treats failure like stand_aside (don't
     * block transitions) but counts it separately so GapDetector can
     * distinguish missing-tooler gaps from broken-infrastructure gaps.
     */
    static final String MSG_FAILURE = "failure";
    /** An agent started waiting for accelerator capacity. */
    private static final String MSG_WAITING = "waiting";
    /** Stand-aside reason: every accelerator that could hold the model stayed busy. */
    static final String REASON_ACCELERATOR_BUSY = ai.kubemoot.agent.modelserver.NoFitException.REASON_ACCELERATOR_BUSY;
    /** The old value of {@link #REASON_ACCELERATOR_BUSY}, accepted from an older publisher for one release. */
    static final String REASON_GPU_BUSY_DEPRECATED = ai.kubemoot.agent.modelserver.NoFitException.REASON_GPU_BUSY_DEPRECATED;
    /** Stand-aside reason: no accelerator can ever hold the model. */
    static final String REASON_MODEL_TOO_LARGE = ai.kubemoot.agent.modelserver.NoFitException.REASON_MODEL_TOO_LARGE;
    /** Stand-aside reason: the prompt is larger than every accelerator's context window for the model. */
    static final String REASON_PROMPT_TOO_LARGE = ai.kubemoot.agent.modelserver.NoFitException.REASON_PROMPT_TOO_LARGE;
    /** The stand-aside reasons that mean the cluster, not the crew, kept an agent out. */
    private static final Set<String> CAPACITY_REASONS =
            Set.of(REASON_ACCELERATOR_BUSY, REASON_GPU_BUSY_DEPRECATED, REASON_MODEL_TOO_LARGE, REASON_PROMPT_TOO_LARGE);
    static final String MSG_THREAD_START = "thread_start";
    static final String MSG_ADVISORY_READY = "advisory_ready";
    static final String MSG_REVIEW_READY = "review_ready";
    static final String MSG_SYNTHESIS = "synthesis";
    /** The phases of a thread that the receipt names the coordinator's placed calls by. */
    private static final String PHASE_ADVISORY = MSG_ADVISORY;
    private static final String PHASE_SELECTION = "selection";
    private static final String PHASE_READING = "reading";
    private static final int QUEUED_READING_TURNS = 2;
    private static final String PHASE_SYNTHESIS = MSG_SYNTHESIS;
    static final String MSG_THREAD_CLOSE = "thread_close";
    static final String REVIEW_OFF = "review_off";
    static final String NO_DISAGREEMENT = "no_disagreement";
    /** On thread_close: why the review.when setting skipped the review (absent when it did not). */
    static final String FIELD_REVIEW_SKIPPED = CoordinatorWire.REVIEW_SKIPPED;
    /** On thread_close: how many extra rounds (rechecks and re-convenings) the discussion ran. */
    static final String FIELD_EXTRA_ROUNDS = "extraRounds";
    /** On thread_close: how many of the extra rounds changed the finding or the answer. */
    static final String FIELD_EXTRA_ROUNDS_CHANGED = "extraRoundsChanged";
    /** The outcome of a turn a person stopped: on the close, in the coordinator log and in the message metadata. */
    static final String OUTCOME_STOPPED = "stopped";
    /** What a stopped turn stores and shows in place of an answer: it says a person stopped it. */
    static final String STOPPED_ANSWER = "Stopped by the person who asked, before the crew answered. "
            + "This is not an answer from the crew. What the crew had gathered so far stays in the trace.";
    private static final String MSG_STOP_REQUESTED = "stop_requested";
    private static final String MSG_THREAD_PAUSE = "thread_pause";
    private static final String MSG_THREAD_RESUME = "thread_resume";

    // Orphan-artifact reaper (GC Layer 3). Conservative by design: the grace window is
    // far longer than any discussion, so a live thread's artifacts are never reaped; the
    // reaper only repairs leaks (failed lifecycle delete, coordinator crash). The 48h
    // bucket TTL backstops anything this misses.
    private static final int ORPHAN_REAP_INTERVAL_MINUTES = 30;
    private static final Duration ORPHAN_GRACE = Duration.ofHours(2);
    private static final String MSG_WAKING = "waking";
    private static final String MSG_READY = "ready";

    // Truncation caps (chars), named by purpose. Different purposes keep distinct
    // constants even when the value coincides.
    // conversationId prefix shown in log lines.
    private static final int LOG_ID_PREVIEW_CHARS = 12;
    // user-query snippet shown in a log line.
    private static final int LOG_QUERY_PREVIEW_CHARS = 100;
    // generic content/brief/triage/wisdom snippet shown in logs and the advisory summary.
    private static final int LOG_PREVIEW_CHARS = 200;
    /** A tool name safe to show a user: letters, digits, underscore and hyphen only, so no host, address or error text. */
    private static final java.util.regex.Pattern SOURCE_NAME = java.util.regex.Pattern.compile("[A-Za-z0-9_-]{1,80}");
    // advisory "wisdom" stored in the advisory message content field.
    private static final int ADVISORY_CONTENT_CHARS = 2000;
    // per-agent agree/concern snippet in the review-phase summary.
    private static final int REVIEW_SNIPPET_CHARS = 1000;
    // prior-turn response echoed into advisory/coordinator prompt context.
    private static final int CONTEXT_RESPONSE_CHARS = 300;
    // prior-turn response echoed into the subcommittee-selection prompt.
    private static final int SELECTION_CONTEXT_RESPONSE_CHARS = 200;
    // content cap when republishing a message to a thread (bus hygiene for
    // intra-discussion findings; the synthesis is exempt - see below).
    private static final int PUBLISHED_CONTENT_CHARS = 5000;
    // The synthesis is the terminal answer streamed to the user, who is NOT
    // artifact-aware. Unlike a finding it is published WHOLE (a generous cap well
    // under the NATS payload limit) so the user always sees the complete answer,
    // and the internal file descriptions are stripped so the user is never
    // handed an /kubemoot/workspace/<key> path they cannot open. See [[Measurement
    // Integrity - Grade Inflation and Fabrication]].
    private static final int SYNTHESIS_CONTENT_CHARS = 200_000;
    // turn response persisted to the conversation-history KV record.
    private static final int PERSISTED_RESPONSE_CHARS = 500;
    // resume content snippet shown in a parse-failure debug log.
    private static final int RESUME_PARSE_LOG_CHARS = 50;

    // Generous deadline (ms) granted to an agent waking from scale-to-zero.
    private static final long WAKING_DEADLINE_MS = 60_000;
    // Age (seconds) after which a CLOSED thread is evicted from the in-memory map.
    private static final long CLOSED_THREAD_EVICT_SECONDS = 600;
    // Age (seconds) after which a non-CLOSED zombie thread is force-closed and evicted.
    private static final long ZOMBIE_THREAD_EVICT_SECONDS = 1800;

    // Closes a quoted user-query value in a prompt builder: literal `"` then a blank line.
    private static final String SELECTION_FILE = "subcommittee-selection.md";

    /** The prompt file that holds the headings and notes written around the context of a turn. */
    static final String BLOCKS_FILE = "context-blocks.md";
    private static final String TRIAGE_FILE = "triage.md";
    private static final String CONTEXT_FILE = "conversation-context.md";

    // JSON field name for technologies in metadata
    private static final String FIELD_TECHNOLOGIES = "technologies";

    // JSON field names for the new combined select+brief LLM output
    private static final String FIELD_SELECTED = "selected";
    private static final String FIELD_BRIEF = "brief";
    private static final String FIELD_ANSWER = "answer";

    // Additional field name constants (NATS message metadata keys)
    private static final String FIELD_CREW = "crew";
    private static final String FIELD_NAMESPACE = "namespace";
    private static final String FIELD_CONVERSATION_ID = "conversationId";
    /** The thread_start metadata key that joins a thread to the door's record of the call that started it. */
    static final String FIELD_REQUEST_ID = "requestId";
    /** The door's message into a thread whose crew called another crew: the callee's answer, or why there is none. */
    static final String MSG_PEER_ANSWER = "peer_answer";
    /** The peerOutcome of a call to another crew that brought an answer. */
    private static final String PEER_SETTLED = "settled";
    /** The operator's status of a request for help: the agent that asked reads it from its tool, so the table does not. */
    private static final String MSG_RECRUIT_STATUS = "recruit_status";
    private static final String FIELD_USER_QUERY = "userQuery";
    private static final String FIELD_PRIMARY_CHANNEL = "primaryChannel";
    private static final String FIELD_CONVERSATION_CONTEXT = "conversationContext";
    private static final String FIELD_INNER_CIRCLE = "innerCircle";
    private static final String FIELD_REVIEW_BASIS = "reviewBasis";
    private static final String FIELD_OVERALL_CONFIDENCE = "overallConfidence";
    private static final String FIELD_INFERENCE_MS = "inferenceMs";
    private static final String FIELD_INPUT_TOKENS = "inputTokens";
    private static final String FIELD_OUTPUT_TOKENS = "outputTokens";

    // Channel constants
    private static final String CHANNEL_BROADCAST = "broadcast";
    private static final String CHANNEL_GENERAL = "general";

    // Metadata key constants (NATS message metadata)
    private static final String FIELD_MODEL_NAME = "modelName";
    private static final String UNKNOWN_SERVER = "unknown";
    // Token-count map keys (input/output) used in the synthesis token report
    private static final String TOKENS_IN = "in";
    private static final String TOKENS_OUT = "out";

    // Conversation context field constants
    private static final String FIELD_QUERY = "query";
    private static final String KEY_SIGNAL = "signal";
    private static final String KEY_TARGET = "target";
    private static final String KEY_RESUMES = "resumes";
    private static final String KEY_HISTORY = "history";
    private static final String KEY_TURNS = "turns";
    private static final String FIELD_RESPONSE = "response";
    private static final String FIELD_NAME = "name";
    private static final String FIELD_REASON = "reason";
    private static final String FIELD_AGENTS = "agents";
    private static final String FIELD_WISDOM = "wisdom";
    private static final String FIELD_LAYERS = "layers";
    private static final String FIELD_CONFIDENCE = "confidence";
    private static final String FIELD_ROLE = "role";
    private static final String FIELD_DESCRIPTION = "description";
    private static final String FIELD_TOOLS = "tools";
    private static final String ROLE_TOOLER = "tooler";
    private static final String ROLE_ANALYST = "analyst";
    private static final String ROLE_RESEARCHER = "researcher";
    private static final String KIND_SKILL = "skill";
    private static final String FIELD_KIND = "kind";
    private static final String FIELD_SKILLS = "skills";
    private static final String FIELD_SELECTED_SKILLS = "selectedSkills";
    private static final String SKILLS_CATALOG_HEADER = "Skills available:";

    // NATS subject prefix

    // Configurable timing constants for phase transitions.
    // Defaults suit a mix of fast and slow accelerators.
    private final int settleSeconds;
    private final int minEvalSeconds;
    private final int minReviewSeconds;

    /** Declarative phase machine: phase -> how the checker advances out of it. */
    private final Map<Phase, PhaseRule> autoTransitions;

    private final NatsConnectionProvider natsProvider;
    private final OutageAwarePublisher outage;
    private final AgentProperties properties;
    private final ChatService chatService;
    private final DiscussionMetrics metrics;
    /** Claims that point to their sources, as the synthesis reads them; off unless the Crew turns them on. */
    private final ClaimsWiring claimsWiring;
    private final LatencyTracker latencyTracker;
    /**
     * The server each agent's last timed call ran on, from its terminal signals. The
     * signals sent before a call (evaluating, heartbeat) name no server, so the
     * deadline for the next call looks up the latency of the server the last one used.
     */
    private final Map<String, String> lastServerByAgent = new ConcurrentHashMap<>();
    private final ResumeSearchClient resumeSearchClient;
    private final boolean coordinator;
    // When the crew declares any analyst-role agent, the coordinator must run the
    // REVIEW phase (where analysts self-select) rather than taking the single-agree
    // fast path that skips it. Set by the operator (KUBEMOOT_DISCUSS_HAS_ANALYSTS).
    private final boolean hasAnalysts;
    // Which analysts review, as the crew's consensus archetype declares it
    // (KUBEMOOT_DISCUSS_REVIEW_CONVENE, _FALLBACK, _GENERALISTS and _ORDER, set by the operator).
    private final ReviewConvening.Policy reviewPolicy;
    /** Whether and how the contributors ratify the draft (KUBEMOOT_DISCUSS_RATIFY_*, set by the operator). */
    private final RatifyPolicy ratifyPolicy;
    /** Most clarifying questions relayed per thread, from the archetype's recheck block (0: none). */
    private final int recheckMaxRounds;
    /** The one second brief a question may have, when the archetype allows it. */
    private final SecondBrief secondBrief;
    // Whether the coordinator may answer a turn directly (empty tooler selection).
    // Off for single-specialist crews (the fitness judge) so the coordinator always
    // delegates to its specialist. Set via KUBEMOOT_DISCUSS_ANSWER_DIRECTLY.
    private final boolean answerDirectlyEnabled;
    private final int advisoryTimeoutSeconds;
    private final int evaluationTimeoutSeconds;
    private final int reviewTimeoutSeconds;
    private final int synthesisTimeoutSeconds;
    private final List<String> channels;
    private final long evalGraceMs;

    private final ConcurrentHashMap<String, ThreadState> threads = new ConcurrentHashMap<>();
    private final ConcurrentHashMap<String, CompletableFuture<String>> pendingResults = new ConcurrentHashMap<>();

    /** Writes each decision to the thread's coordinator log; does nothing unless KUBEMOOT_COORDINATOR_EVENT_LOG is true. */
    private final AtomicReference<CoordinatorEventRecorder> events = new AtomicReference<>();
    /** The discussion, its phases and who was convened, as trace spans. */
    private final DiscussionSpans spans = new DiscussionSpans();

    /** Picks up the threads a restarted coordinator had in flight; does nothing unless KUBEMOOT_COORDINATOR_RESUME is true. */
    private final AtomicReference<CoordinatorResume> resume = new AtomicReference<>(CoordinatorResume.off());

    /** Per-thread ownership leases, so more than one replica can run; does nothing unless KUBEMOOT_COORDINATOR_LEASE is true. */
    private final AtomicReference<CoordinatorLeases> leases = new AtomicReference<>(CoordinatorLeases.off());

    // Conversation history: durable via NATS KV, with in-memory read-through cache.
    // Allows follow-up questions to reference prior answers (e.g., "How many of these rigs have GPUs?")
    private final ConcurrentHashMap<String, ConversationHistory> conversationCache = new ConcurrentHashMap<>();
    private final int maxConversationTurns;
    private final int conversationTtlMinutes;

    private final ScheduledExecutorService scheduler = Executors.newScheduledThreadPool(2);
    private SubscribeRetry subscribeRetry = new SubscribeRetry("discussion-orchestrator");
    /** Set once the periodic tasks are scheduled, so a retried subscribe never schedules them again. */
    private final AtomicBoolean periodicTasksStarted = new AtomicBoolean();
    // Separate executor for LLM calls so they never starve the scheduler's
    // periodic tasks (checkPhaseTransitions, cleanupOldThreads).
    private final ExecutorService llmExecutor = Executors.newCachedThreadPool();
    private final AtomicInteger llmInFlight = new AtomicInteger();

    // System prompt loaded from file (composed by operator from PromptModules)
    private volatile String systemPromptCache;

    // Crew resumes loaded from ConfigMap-mounted file (generated by operator).
    // The mount location is resolved from config (key below) rather than a
    // hardcoded path literal so it is deployment-overridable; the default
    // preserves prior behavior.
    private static final String CREW_RESUMES_PATH_KEY = "kubemoot.discuss.crew-resumes-path";
    // The path IS customizable via CREW_RESUMES_PATH_KEY (above); this is only the
    // default. The literal default is unavoidable, so the S1075 "get from a parameter"
    // intent is already satisfied.
    private static final String DEFAULT_CREW_RESUMES_PATH = "/app/config/crew-resumes.json"; // NOSONAR S1075
    private final String crewResumesPath = org.eclipse.microprofile.config.ConfigProvider.getConfig()
            .getOptionalValue(CREW_RESUMES_PATH_KEY, String.class)
            .orElse(DEFAULT_CREW_RESUMES_PATH);
    // NATS KV bucket the operator keeps current with each crew's full capability
    // catalog (key = crew name). The coordinator reads it when no resumes file is
    // mounted - the grounding source for reasoning-based subcommittee selection.
    private volatile String crewResumesCache;
    // Where the cached catalog came from: a mounted file is read once; a KV catalog is
    // re-checked by revision at each discussion so an added agent or skill is seen.
    private volatile boolean crewResumesFromFile;
    private volatile long crewResumesRevision = -1;
    // One reload at a time: the catalog, its revision, and the known agent and skill
    // names change together, so concurrent discussions never pair one with another's.
    private final Object crewResumesLock = new Object();
    private final AtomicReference<List<String>> knownAgentNames = new AtomicReference<>(List.of());
    private final AtomicReference<List<String>> knownSkillNames = new AtomicReference<>(List.of());

    /** Package-private: inject known agent names for unit tests without file I/O. */
    void loadKnownAgentNamesForTest(List<String> names) {
        knownAgentNames.set(List.copyOf(names));
    }

    /** Package-private: inject known skill names for unit tests without file I/O. */
    void loadKnownSkillNamesForTest(List<String> names) {
        knownSkillNames.set(List.copyOf(names));
    }

    /** Package-private: register a pending result future so a unit test can observe completion. */
    CompletableFuture<String> registerPendingForTest(String threadId) {
        return pendingResults.computeIfAbsent(threadId, k -> new CompletableFuture<>());
    }


    @Inject
    public DiscussionOrchestrator(
            NatsConnectionProvider natsProvider,
            AgentProperties properties,
            ChatService chatService,
            DiscussionMetrics metrics,
            LatencyTracker latencyTracker,
            ResumeSearchClient resumeSearchClient
    ) {
        this(natsProvider, properties, chatService, metrics, latencyTracker, resumeSearchClient,
                new OutageAwarePublisher(natsProvider));
    }

    /** As above, with the publisher that carries the answer through a NATS outage. */
    DiscussionOrchestrator(
            NatsConnectionProvider natsProvider,
            AgentProperties properties,
            ChatService chatService,
            DiscussionMetrics metrics,
            LatencyTracker latencyTracker,
            ResumeSearchClient resumeSearchClient,
            OutageAwarePublisher outage
    ) {
        this.natsProvider = natsProvider;
        this.outage = outage;
        this.properties = properties;
        this.chatService = chatService;
        this.metrics = metrics;
        this.claimsWiring = ClaimsWiring.configured(natsProvider, chatService, metrics);
        this.latencyTracker = latencyTracker;
        this.resumeSearchClient = resumeSearchClient;
        this.coordinator = properties.discuss().coordinator();
        this.hasAnalysts = properties.discuss().hasAnalysts();
        this.reviewPolicy = ReviewConvening.policy(
                properties.discuss().reviewConvene(), properties.discuss().reviewFallback(),
                properties.discuss().reviewGeneralists(), properties.discuss().reviewOrder(),
                properties.discuss().reviewWhen());
        this.ratifyPolicy = RatifyPolicy.of(properties.discuss().ratifyEnabled(),
                properties.discuss().ratifyMaxRounds(), properties.discuss().ratifyRoster());
        this.recheckMaxRounds = recheckRounds(properties.discuss().recheckMaxRounds());
        this.secondBrief = new SecondBrief(this, properties.discuss().secondBriefMaxRounds());
        this.answerDirectlyEnabled = properties.discuss().answerDirectly();
        int advTimeout = properties.discuss().advisoryTimeoutSeconds();
        this.advisoryTimeoutSeconds = advTimeout > 0 ? advTimeout : 10;
        int evalTimeout = properties.discuss().evaluationTimeoutSeconds();
        this.evaluationTimeoutSeconds = evalTimeout > 0 ? evalTimeout : 15;
        int revTimeout = properties.discuss().reviewTimeoutSeconds();
        this.reviewTimeoutSeconds = revTimeout > 0 ? revTimeout : 15;
        int synthTimeout = properties.discuss().synthesisTimeoutSeconds();
        this.synthesisTimeoutSeconds = synthTimeout > 0 ? synthTimeout : 90;
        this.settleSeconds = properties.discuss().settleSeconds();
        this.minEvalSeconds = properties.discuss().minEvalSeconds();
        this.minReviewSeconds = properties.discuss().minReviewSeconds();
        this.evalGraceMs = properties.discuss().evalGraceSeconds() * 1000L;
        this.maxConversationTurns = properties.discuss().conversationMaxTurns();
        this.conversationTtlMinutes = properties.discuss().conversationTtlMinutes();

        String channelsConfig = properties.discuss().channels().orElse("");
        if (!channelsConfig.isEmpty()) {
            this.channels = Arrays.asList(channelsConfig.split(","));
        } else {
            this.channels = List.of();
        }

        this.autoTransitions = buildAutoTransitions();
        this.events.set(CoordinatorEventRecorder.fromConfig(properties.agentName(), natsProvider, mapper, metrics));
        this.resume.set(CoordinatorResume.fromConfig(this, natsProvider, mapper, metrics));
        this.leases.set(resume.get().leases());
    }

    /** Package-private: replace the event recorder, so a unit test can read the events a thread writes. */
    void useEventRecorder(CoordinatorEventRecorder recorder) {
        this.events.set(recorder);
    }

    /** Package-private: replace the resume, so a unit test can restart a coordinator on a fake bus. */
    void useResume(CoordinatorResume replacement) {
        this.resume.set(replacement);
        this.leases.set(replacement.leases());
    }

    CoordinatorLeases leases() {
        return leases.get();
    }

    CoordinatorEventRecorder recorder() {
        return events.get();
    }

    CoordinatorResume resume() {
        return resume.get();
    }

    public boolean isEnabled() {
        return coordinator && !channels.isEmpty() && natsProvider.isAvailable();
    }

    void onStart(@Observes StartupEvent event) {
        if (!coordinator) {
            log.info("Not a coordinator — discussion orchestrator disabled");
            return;
        }

        if (channels.isEmpty() || !natsProvider.isConfigured()) {
            log.info("Discussion orchestrator disabled (no channels or NATS not configured)");
            return;
        }

        if (!subscribeRetry.attemptOrRetry(this::trySubscribe)) {
            log.info("NATS not yet available - the orchestrator retries the subscription with backoff");
        }
    }

    /** Test seam: retry on a short backoff so a test waits on the state, not on 30 s. */
    void setSubscribeRetryForTest(SubscribeRetry retry) {
        this.subscribeRetry = retry;
    }

    @PreDestroy
    void stopRetrying() {
        subscribeRetry.stop();
    }

    /**
     * A stopping replica stops acting on its threads and gives their leases up, so another replica
     * takes them at once instead of after the lease lapses.
     */
    void onShutdown(@Observes ShutdownEvent event) {
        if (leases.get().enabled()) {
            threads.values().forEach(state -> state.trace.fence());
            leases.get().releaseAll();
        }
    }

    /** One subscribe attempt; false when NATS is not reachable yet or a subscription failed. */
    // Visible for testing
    boolean trySubscribe() {
        Connection conn = natsProvider.getConnection();
        if (conn == null) return false;

        // The periodic tasks start inside the attempt, last, so a failed attempt closes its
        // dispatcher and the retry starts them exactly once.
        return SubscribeRetry.onNewDispatcher(conn, "Coordinator", dispatcher -> {
            subscribeAll(conn, dispatcher);
            startPeriodicTasks();
        });
    }

    private void subscribeAll(Connection conn, Dispatcher dispatcher) {
        // With resume on, find the threads the last coordinator left in flight and hold their live
        // messages back before the subscription below delivers any.
        resume.get().discover();

        // Subscribe to this namespace's crew-scoped discussion subjects
        CrewScope scope = natsProvider.scope();
        String sub = scope.discussWildcard();
        if (leases.get().enabled()) {
            // A stream consumer, so each message arrives with its stream sequence (see DiscussionFeed).
            DiscussionFeed.subscribe(conn, dispatcher, scope.discussStream(), sub, this::handleMessage);
        } else {
            dispatcher.subscribe(sub, msg -> {
                if (!ProvenanceCheck.acceptCore(msg, "Coordinator discussion")) {
                    return;
                }
                try (var ignored = AgentTrace.extract(msg.getHeaders()).makeCurrent()) {
                    handleMessage(new String(msg.getData()));
                } catch (Exception e) {
                    log.debug("Error handling orchestrator message: {}", LogContent.reason(e));
                }
            });
        }

        // Subscribe to lifecycle signals (waking/ready) on a separate subject tree.
        // These are published outside KUBEMOOT_DISCUSS JetStream to prevent bootstrap
        // storms where waking signals create consumer lag that wakes more agents.
        String lifecycleSub = scope.lifecycleWildcard();
        dispatcher.subscribe(lifecycleSub, msg -> {
            if (!ProvenanceCheck.acceptCore(msg, "Coordinator lifecycle")) {
                return;
            }
            try {
                handleMessage(new String(msg.getData()));
            } catch (Exception e) {
                log.debug("Error handling lifecycle message: {}", LogContent.reason(e));
            }
        });
        log.info("Subscribed to lifecycle signals: {}", lifecycleSub);
    }

    // Visible for testing
    void startPeriodicTasks() {
        if (!periodicTasksStarted.compareAndSet(false, true)) {
            return;
        }
        // Phase transition checker (1s interval for responsive signal-driven transitions)
        scheduler.scheduleAtFixedRate(this::checkPhaseTransitions, 1, 1, TimeUnit.SECONDS);

        // Periodic cleanup of old threads
        scheduler.scheduleAtFixedRate(this::cleanupOldThreads, 1, 1, TimeUnit.MINUTES);

        // Periodic orphan-artifact reaper (GC Layer 3) - repairs leaked artifacts whose
        // thread is gone. Coordinator-only (this whole method is) and crew-scoped.
        scheduler.scheduleAtFixedRate(this::reapOrphanArtifacts,
                ORPHAN_REAP_INTERVAL_MINUTES, ORPHAN_REAP_INTERVAL_MINUTES, TimeUnit.MINUTES);

        resume.get().launch(llmExecutor);
        startLeases();

        log.info("Discussion orchestrator active: advisory={}s, review={}s, synthesis={}s, minEval={}s, settle={}s, channels={}",
                advisoryTimeoutSeconds, reviewTimeoutSeconds, synthesisTimeoutSeconds, minEvalSeconds, settleSeconds, channels);
    }

    /** With leases on: renews them, and looks for threads whose owner stopped renewing. */
    private void startLeases() {
        if (!leases.get().enabled()) {
            return;
        }
        leases.get().start(scheduler);
        scheduler.scheduleWithFixedDelay(() -> resume.get().scan(llmExecutor), CoordinatorResume.SCAN_EVERY.toMillis(),
                CoordinatorResume.SCAN_EVERY.toMillis(), TimeUnit.MILLISECONDS);
        log.info("Coordinator leases are on: this replica owns the threads it holds a lease for");
    }

    /**
     * Synchronous bridge for the chat API.
     * Starts a thread, waits for phased synthesis or timeout.
     * Links threads via conversationId for follow-up context.
     */
    public record OrchestrateResult(String threadId, String response) {}

    public OrchestrateResult orchestrate(String userQuery, String conversationId, String crew) {
        return orchestrate(userQuery, conversationId, crew, null);
    }

    /**
     * {@link #orchestrate(String, String, String)} for a question whose requester (time zone
     * and local date-time, as the client reported them) travels on the thread to every agent;
     * null when the client sent none.
     */
    public OrchestrateResult orchestrate(String userQuery, String conversationId, String crew,
                                         Requester requester) {
        return orchestrate(userQuery, conversationId, crew, requester, 0);
    }

    /**
     * {@link #orchestrate(String, String, String, Requester)} for a question taken from the
     * request queue as the message at stream sequence {@code requestSeq} (0: not from the
     * queue). A restarted coordinator that is handed the same request again finds the thread
     * that request started, in flight or closed, instead of starting another.
     */
    public OrchestrateResult orchestrate(String userQuery, String conversationId, String crew,
                                         Requester requester, long requestSeq) {
        return orchestrate(userQuery, conversationId, crew, requester, null, requestSeq);
    }

    /**
     * {@link #orchestrate(String, String, String, Requester, long)} for a question the gateway
     * verified a principal for: it is copied onto the thread's thread_start the way the requester
     * is, so every agent keeps it for the thread. null when the request carried none.
     */
    public OrchestrateResult orchestrate(String userQuery, String conversationId, String crew,
                                         Requester requester, Principal principal, long requestSeq) {
        return orchestrate(userQuery, conversationId, crew, requester, principal, null, requestSeq);
    }

    /**
     * {@link #orchestrate(String, String, String, Requester, Principal, long)} for a request the door made
     * because another crew called this one: {@code requestId} is copied onto the thread's thread_start. null
     * for a person's question.
     */
    public OrchestrateResult orchestrate(String userQuery, String conversationId, String crew,
                                         Requester requester, Principal principal, String requestId,
                                         long requestSeq) {
        return orchestrate(userQuery, conversationId, crew, new Asker(requester, principal, requestId),
                requestSeq, 0);
    }

    /**
     * One try at the request. When the thread it started is lost to another replica (its lease
     * lapsed, or its log shows another writer), the request finds that thread in the log and waits
     * for it there, a bounded number of times, instead of starting a second thread or acknowledging
     * a request whose answer nobody here is writing.
     */
    private OrchestrateResult orchestrate(String userQuery, String conversationId, String crew,
                                          Asker asker, long requestSeq, int followed) {
        try {
            return attempt(userQuery, conversationId, crew, asker, requestSeq);
        } catch (ThreadLostException lost) {
            if (requestSeq <= 0 || followed >= MAX_FOLLOWS) {
                log.warn("Thread {} is owned by another coordinator and is not followed", LogContent.reason(lost));
                return null;
            }
            log.info("Thread {} is owned by another coordinator now; following it", LogContent.reason(lost));
            return orchestrate(userQuery, conversationId, crew, asker, requestSeq, followed + 1);
        }
    }

    private OrchestrateResult attempt(String userQuery, String conversationId, String crew, Asker asker,
                                      long requestSeq) {
        Connection conn = isEnabled() ? natsProvider.getConnection() : null;
        if (conn == null) return null;

        var request = new ThreadStart(userQuery, conversationId, crew, asker);
        var match = resume.get().matchRequest(requestSeq);
        if (match != null && match.closed()) {
            return answerFromClosedThread(match, request);
        }
        String threadId = match != null ? match.threadId() : UUID.randomUUID().toString();
        return runAndRecover(conn, request, match, threadId, requestSeq);
    }

    private OrchestrateResult runAndRecover(Connection conn, ThreadStart request, RequestMatch match, String threadId,
                                            long requestSeq) {
        try {
            return new OrchestrateResult(threadId, runThread(conn, request, match, threadId, requestSeq));
        } catch (ThreadLostException lost) {
            throw lost;
        } catch (TimeoutException e) {
            log.info("Thread {} timed out waiting for synthesis (budget={}s)", threadId, totalBudgetSeconds());
            metrics.threadTimedOut();
            pendingResults.remove(threadId);
            return new OrchestrateResult(threadId, null);
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
            log.warn("Discussion orchestration failed for thread {}: {}", threadId, LogContent.reason(e));
            pendingResults.remove(threadId);
            return null;
        } catch (Exception e) {
            log.warn("Discussion orchestration failed for thread {}: {}", threadId, LogContent.reason(e));
            pendingResults.remove(threadId);
            return null;
        }
    }

    /** The thread a call waits for is now owned by another replica; the message is the thread's id. */
    static final class ThreadLostException extends RuntimeException {
        private static final long serialVersionUID = 1L;

        ThreadLostException(String threadId) {
            super(threadId);
        }
    }

    /** How often one request follows its thread to another replica before it gives up. */
    private static final int MAX_FOLLOWS = 3;

    /**
     * The question a thread is started for, as the request carried it. A restarted
     * coordinator needs it again to publish the question of a thread that never got that far.
     */
    private record ThreadStart(String userQuery, String conversationId, String crew, Asker asker) {}

    /**
     * Who asked: the client's time and the principal the gateway verified; either may be null. The
     * requestId is set only when the door made the request because another crew called this one; it is
     * copied onto the thread_start so the door can join the thread to its record of the call.
     */
    record Asker(Requester requester, Principal principal, String requestId) {
        static final Asker NONE = new Asker(null, null, null);

        Asker(Requester requester, Principal principal) {
            this(requester, principal, null);
        }
    }

    /**
     * The watchdog (forceCloseIfOverCeiling) completes the future at the hard ceiling, so the
     * future.get budget is only the ultimate fallback: just above the ceiling, not the old
     * 30-minute wait that let a stuck discussion block the request pump.
     * See [[Discussion Request Pump Can Wedge a Crew]].
     */
    private int totalBudgetSeconds() {
        return Math.toIntExact(hardCeilingSeconds() + readingBudgetSeconds()
                + (secondBrief.enabled() ? secondBriefBudgetSeconds() : 0) + 60);
    }

    /**
     * Starts the thread (or, for a request a restarted coordinator was handed again, takes up
     * the one that request started), waits for its answer, and records the conversation turn.
     */
    private String runThread(Connection conn, ThreadStart request, RequestMatch match, String threadId,
                             long requestSeq) throws Exception {
        log.info("{} discussion thread {} (crew={}, conversation={}, question {})", match != null ? "Resuming" : "Starting",
                threadId, request.crew(), truncate(request.conversationId(), LOG_ID_PREVIEW_CHARS),
                LogContent.size(request.userQuery()));
        LogContent.debug(log, "Thread {} question: {}", threadId, truncate(request.userQuery(), LOG_QUERY_PREVIEW_CHARS));
        var state = match != null ? match.live() : initThreadState(threadId, request, CHANNEL_GENERAL, requestSeq);
        if (state.phase == Phase.SUBMITTED) {
            // Primary path: coordinator reasoning call (select+brief) in transitionToEvaluating.
            // Similarity pre-filter is demoted to a fallback within transitionToEvaluating.
            startThread(conn, state, request);
        }

        String result = awaitAnswer(state, match, threadId);

        if (result != null && request.conversationId() != null) {
            recordConversationTurn(request.conversationId(), request.userQuery(), result, threadId, match != null);
        }
        return result;
    }

    /**
     * Waits for the thread's answer. A thread another replica owns ends the wait with
     * {@link ThreadLostException}, so the caller follows it.
     */
    private String awaitAnswer(ThreadState state, RequestMatch match, String threadId) throws ExecutionException, InterruptedException, TimeoutException {
        var future = pendingResults.computeIfAbsent(threadId, k -> new CompletableFuture<>());
        if (leases.get().enabled() && state.trace.fenced()) {
            future.completeExceptionally(new ThreadLostException(threadId));
        }
        if (match != null && state.phase == Phase.CLOSED) {
            completePending(threadId, state.answer);
        }
        try {
            return future.get(totalBudgetSeconds(), TimeUnit.SECONDS);
        } catch (ExecutionException e) {
            if (e.getCause() instanceof ThreadLostException lost) {
                throw lost;
            }
            throw e;
        }
    }

    /** The answer of a thread that closed before the restart; the turn is recorded once. */
    private OrchestrateResult answerFromClosedThread(RequestMatch match, ThreadStart request) {
        log.info("Thread {} for this request already closed; returning its answer", match.threadId());
        String answer = match.answer();
        if (answer != null && request.conversationId() != null) {
            recordConversationTurn(request.conversationId(), request.userQuery(), answer, match.threadId(), true);
        }
        return new OrchestrateResult(match.threadId(), answer);
    }

    private ThreadState initThreadState(String threadId, ThreadStart request, String primaryChannel,
                                         long requestSeq) {
        var state = new ThreadState(threadId);
        state.userQuery = request.userQuery();
        state.primaryChannel = primaryChannel;
        state.conversationId = request.conversationId();
        state.crew = request.crew();
        state.asker.set(request.asker());
        // Tied to a request only when a restarted coordinator can use it to find the thread again.
        state.requestSeq = resume.get().enabled() ? requestSeq : 0;
        if (!leases.get().acquire(threadId)) {
            throw new IllegalStateException("the lease for thread " + threadId + " could not be taken");
        }
        threads.put(threadId, state);
        metrics.threadStarted();
        events.get().opened(state, "request");
        spans.opened(threadId, state.crew, "request");
        return state;
    }

    // Visible for testing
    Map<String, Object> buildThreadStartMetadata(String userQuery, String primaryChannel,
                                                          String conversationId, List<?> conversationContext,
                                                          String crew, String threadId) {
        return buildThreadStartMetadata(userQuery, primaryChannel, conversationId, conversationContext, crew,
                threadId, Asker.NONE);
    }

    // Visible for testing
    Map<String, Object> buildThreadStartMetadata(String userQuery, String primaryChannel,
                                                          String conversationId, List<?> conversationContext,
                                                          String crew, String threadId, Requester requester) {
        return buildThreadStartMetadata(userQuery, primaryChannel, conversationId, conversationContext, crew,
                threadId, new Asker(requester, null));
    }

    // Visible for testing
    Map<String, Object> buildThreadStartMetadata(String userQuery, String primaryChannel,
                                                          String conversationId, List<?> conversationContext,
                                                          String crew, String threadId, Asker asker) {
        var metadata = new HashMap<String, Object>();
        metadata.put(FIELD_USER_QUERY, userQuery);
        metadata.put(FIELD_PRIMARY_CHANNEL, primaryChannel);
        if (conversationId != null) {
            metadata.put(FIELD_CONVERSATION_ID, conversationId);
        }
        if (!conversationContext.isEmpty()) {
            metadata.put(FIELD_CONVERSATION_CONTEXT, conversationContext);
            log.info("Thread {} includes {} prior turns from conversation {}",
                    threadId, conversationContext.size(), truncate(conversationId, LOG_ID_PREVIEW_CHARS));
        }
        if (crew != null && !crew.isEmpty()) {
            metadata.put(FIELD_CREW, crew);
        }
        if (asker.requester() != null) {
            metadata.put(Requester.METADATA_KEY, asker.requester().toBusMetadata());
        }
        if (asker.principal() != null) {
            metadata.put(Principal.METADATA_KEY, asker.principal().toBusMetadata());
        }
        if (asker.requestId() != null && !asker.requestId().isBlank()) {
            metadata.put(FIELD_REQUEST_ID, asker.requestId());
        }
        // Crew chart version (provenance): which crew VERSION produced this thread.
        // Absent for hand-applied crews with no chart version.
        properties.crewVersion()
                .filter(v -> !v.isBlank())
                .ifPresent(v -> metadata.put("crewVersion", v));
        return metadata;
    }

    /**
     * Publishes the question to the thread's crew and moves the thread to ADVISORY. With the
     * coordinator log on the message has an id made from the thread's id, so a restarted
     * coordinator that publishes it again is dropped as a repeat.
     */
    private void startThread(Connection conn, ThreadState state, ThreadStart request) throws Exception {
        String threadId = state.threadId;
        String derivedId = resume.get().enabled() ? events.get().openMessageId(state) : null;
        var conversationContext = buildConversationContext(request.conversationId());
        var metadata = buildThreadStartMetadata(request.userQuery(), state.primaryChannel, request.conversationId(),
                conversationContext, request.crew(), threadId, request.asker());
        var payload = mapper.writeValueAsBytes(Map.of(
                FIELD_MESSAGE_ID, DerivedIds.idOrRandom(derivedId),
                FIELD_THREAD_ID, threadId,
                FIELD_AGENT_NAME, properties.agentName(),
                FIELD_MESSAGE_TYPE, MSG_THREAD_START,
                FIELD_CONTENT, request.userQuery(),
                FIELD_CHANNEL, state.primaryChannel,
                FIELD_TIMESTAMP, Instant.now().toString(),
                FIELD_METADATA, metadata
        ));
        // The question is published inside the thread's span, so every agent's turn hangs under it.
        try (var ignored = spans.inThread(threadId)) {
            DerivedIds.publish(conn, broadcastSubject(request.crew(), threadId), payload, derivedId);
        }
        conn.flush(Duration.ofSeconds(2));

        enterAdvisory(state);
        enterPhase(state, MSG_THREAD_START);
        log.info("Thread {} → ADVISORY phase (reasoning select+brief will run in transitionToEvaluating)", threadId);
    }

    /** The one SUBMITTED to ADVISORY edge, shared by a question this coordinator starts and one it takes up. */
    private static void enterAdvisory(ThreadState state) {
        state.phase = Phase.ADVISORY;
        state.phaseStarted = Instant.now();
    }

    /**
     * Feeds a message to the thread's receipt. The coordinator's own terminal-type
     * messages are left out: an agent's signal is counted under the agent's name.
     */
    private void observeForReceipt(ThreadState state, String agentName, String messageType, JsonNode msg,
                                   Instant at) {
        if (properties.agentName().equals(agentName) && DiscussionReceipt.isTerminal(messageType)) {
            return;
        }
        state.receipt.observe(agentName, messageType, msg, at);
    }

    private volatile long lastProgressMillis = System.currentTimeMillis();

    /**
     * When a discussion last moved: a phase was entered, or an agent sent a signal or heartbeat.
     * The request queue keeps a request alive only while this moves.
     */
    public long lastProgressMillis() {
        return lastProgressMillis;
    }

    private void progressed() {
        lastProgressMillis = System.currentTimeMillis();
    }

    /** Enters the thread's current phase in the trace and in the coordinator's event log. */
    private boolean enterPhase(ThreadState state, String reason) {
        progressed();
        spans.phase(state.threadId, state.phase.name().toLowerCase(java.util.Locale.ROOT), reason);
        return events.get().phaseEntered(state, reason);
    }

    /** Ends the thread's spans and writes its close to the coordinator's event log. */
    private boolean closedThread(ThreadState state, String reason, String channel) {
        spans.closed(state.threadId, reason);
        return events.get().closed(state, reason, channel);
    }

    // Visible for testing
    void handleMessage(String data) {
        handleMessage(data, 0);
    }

    /** A live message at {@code streamSequence} of the discussion stream (0 when the feed does not say). */
    void handleMessage(String data, long streamSequence) {
        try {
            var msg = mapper.readTree(data);
            String threadId = JsonFields.text(msg, FIELD_THREAD_ID);
            // A thread being resumed holds its live messages until the ones it missed are applied.
            if (!threadId.isEmpty() && resume.get().holdsLive(threadId, data, streamSequence)) return;
            if (!threadId.isEmpty() && !admits(threadId, msg)) return;
            try (var ignored = spans.inThread(threadId)) {
                applyMessage(msg, ReplayFilter.LIVE, null, streamSequence);
            }
        } catch (com.fasterxml.jackson.core.JsonProcessingException e) {
            log.debug("Failed to parse orchestrator message: {}", LogContent.reason(e));
        } catch (Exception e) {
            // Not a parse error: the message was read and handling it failed, for example for want of a
            // prompt file. That is never a debug line.
            log.warn("Failed to handle an orchestrator message: {}", LogContent.reason(e));
        }
    }

    /**
     * With leases on, every replica hears every message but acts only on the threads it owns. A
     * message for a thread this replica does not hold is dropped, except an external
     * {@code thread_start}, which the replica that wins the thread's lease takes up.
     */
    private boolean admits(String threadId, JsonNode msg) {
        return !leases.get().enabled() || threads.containsKey(threadId) || claimsExternalThread(threadId, msg);
    }

    private boolean claimsExternalThread(String threadId, JsonNode msg) {
        return MSG_THREAD_START.equals(JsonFields.text(msg, FIELD_MESSAGE_TYPE))
                && !properties.agentName().equals(JsonFields.text(msg, FIELD_AGENT_NAME))
                && addressedToThisCrew(msg.path(FIELD_METADATA))
                && leases.get().acquire(threadId);
    }

    /** A live message that waited behind a resume gate; the gate is open, so it is applied as any live message is. */
    void applyHeld(String data, long streamSequence) {
        try {
            applyMessage(mapper.readTree(data), ReplayFilter.LIVE, null, streamSequence);
        } catch (Exception e) {
            log.debug("Failed to apply a held orchestrator message: {}", LogContent.reason(e));
        }
    }

    /**
     * Applies one bus message to its thread: the live subscription's message, or one a
     * restarted coordinator reads back from the stream ({@code filter} then leaves out what
     * the thread's log already recorded). {@code known} is the thread when the caller holds
     * it; null looks it up, creating it for a thread this coordinator has not seen.
     */
    void applyMessage(JsonNode msg, ReplayFilter filter, ThreadState known) {
        applyMessage(msg, filter, known, 0);
    }

    /** {@link #applyMessage(JsonNode, ReplayFilter, ThreadState)} for the message at {@code streamSequence} (0: unknown). */
    void applyMessage(JsonNode msg, ReplayFilter filter, ThreadState known, long streamSequence) {
        String threadId = JsonFields.text(msg, FIELD_THREAD_ID);
        String agentName = JsonFields.text(msg, FIELD_AGENT_NAME);
        String messageType = JsonFields.text(msg, FIELD_MESSAGE_TYPE);
        String content = JsonFields.text(msg, FIELD_CONTENT);

        // Waking/ready signals have empty threadId: apply to all active threads
        if (threadId.isEmpty()) {
            handleThreadlessSignal(agentName, messageType);
            return;
        }

        // Skip messages we published ourselves that would otherwise echo back.
        if (isOwnControlEcho(agentName, messageType)) return;

        var state = known != null ? known : threads.computeIfAbsent(threadId, k -> new ThreadState(threadId));
        if (events.get().fenced(state)) return;

        if (isDuplicateMessage(state, msg)) return;
        noteSequence(state, messageType, streamSequence);

        // Ratification traffic (the draft and the replies to it) is kept out of the discussion the
        // synthesis reads; it has its own state, and only a reply to the current round counts.
        if (isRatifyTraffic(state, msg, messageType)) {
            observeForReceipt(state, agentName, messageType, msg, Instant.now());
            applyRatifyTraffic(state, agentName, messageType, content, msg);
            return;
        }
        applyToThread(state, msg, filter, streamSequence);
    }

    /** Applies a message that is part of the discussion itself (not ratification traffic) to its thread. */
    private void applyToThread(ThreadState state, JsonNode msg, ReplayFilter filter, long streamSequence) {
        String agentName = JsonFields.text(msg, FIELD_AGENT_NAME);
        String messageType = JsonFields.text(msg, FIELD_MESSAGE_TYPE);
        String content = JsonFields.text(msg, FIELD_CONTENT);
        String channel = JsonFields.text(msg, FIELD_CHANNEL, CHANNEL_GENERAL);
        if (isHoldingNotice(state, msg, messageType)) {
            return; // a call began or a request moved: state for the coordinator, no evidence
        }
        var messageRecord = new MessageRecord(agentName, messageType, content, channel, Instant.now(), false,
                claimsWiring.evidenceOf(msg, FIELD_METADATA), UnreadResults.received(msg, agentName),
                SignalVerdicts.loneStatement(messageType, msg.path(FIELD_METADATA)));
        state.messages.add(messageRecord);
        noteMarkupOnly(state, messageRecord);
        observeForReceipt(state, agentName, messageType, msg, messageRecord.timestamp());
        if (DegradedNotices.MSG_NOTICE.equals(messageType) || MSG_PEER_ANSWER.equals(messageType)) {
            return; // a statement for the table: read by the synthesis and the reviewers, never a signal
        }

        trackThreadStart(state, msg, messageType, channel);
        takeUpExternalThreadStart(state, msg, agentName, messageType);

        // External dashboard controls (stop / pause / resume) short-circuit.
        if (handleControlMessage(state, msg, filter, streamSequence)) return;

        // Track advisory arrival (published by coordinator's inline advisory generation)
        trackAdvisoryMetadata(state, msg, messageType, content);

        // Track agent signals during EVALUATING and REVIEW phases
        if (!properties.agentName().equals(agentName) && filter.appliesSignal(messageType, msg)) {
            handleAgentSignal(state, agentName, messageType, content, msg);
        }

        // Handle human reply on closed thread: reopen to EVALUATING
        handleThreadReopen(state, state.threadId, messageType, agentName);
    }

    /** Says once, as it arrives, that a contribution held no words of its own, only tool-call markup. */
    private static void noteMarkupOnly(ThreadState state, MessageRecord received) {
        if (DiscussionFacts.heldOnlyToolCallMarkup(received.messageType(), received.findingText())) {
            log.warn("Thread {} - a contribution held only tool-call markup ({}); it counts as no findings",
                    state.threadId, LogContent.size(received.content()));
        }
    }

    /**
     * True for a message that only moves a hold: the door saying a call to another crew began, or the operator
     * saying where a request for help stands, which the agent that asked reads from its tool's answer. Neither is
     * evidence for the table.
     */
    private boolean isHoldingNotice(ThreadState state, JsonNode msg, String messageType) {
        if (MSG_RECRUIT_STATUS.equals(messageType)) {
            return true;
        }
        return MSG_PEER_ANSWER.equals(messageType) && notePeerCall(state, msg);
    }

    /** Records a call to another crew beginning or ending; true when the message is only the beginning. */
    private static boolean notePeerCall(ThreadState state, JsonNode msg) {
        JsonNode metadata = msg.path(FIELD_METADATA);
        String outcome = metadata.path("peerOutcome").asText("");
        if (PEER_SETTLED.equals(outcome)) {
            state.peerAnswered = true;
        }
        return state.peerCalls.apply(metadata.path(FIELD_REQUEST_ID).asText(""), outcome);
    }

    /**
     * An external stop, pause or resume: applied unless a replay shows it came before the
     * thread's last logged decision, when its effect is already in the log. True for any
     * control message, applied or not, so the caller stops processing it.
     */
    private boolean handleControlMessage(ThreadState state, JsonNode msg, ReplayFilter filter, long streamSequence) {
        boolean handled = handleExternalControl(state, state.threadId, JsonFields.text(msg, FIELD_AGENT_NAME),
                JsonFields.text(msg, FIELD_MESSAGE_TYPE), filter.appliesControl(msg, streamSequence));
        if (handled) {
            // Stamped once the control's effect is decided (and logged), never before: an event
            // written in between must not claim a sequence whose control it does not account for.
            state.raiseDiscussSeq(streamSequence);
        }
        return handled;
    }

    /** Records the stream sequence a message was applied at; a control is recorded after it is handled. */
    private static void noteSequence(ThreadState state, String messageType, long streamSequence) {
        boolean control = MSG_STOP_REQUESTED.equals(messageType) || MSG_THREAD_PAUSE.equals(messageType)
                || MSG_THREAD_RESUME.equals(messageType);
        if (!control) {
            state.raiseDiscussSeq(streamSequence);
        }
    }

    /** A threadless waking/ready signal from another agent applies to all active threads. */
    private void handleThreadlessSignal(String agentName, String messageType) {
        if (!properties.agentName().equals(agentName)
                && (MSG_WAKING.equals(messageType) || MSG_READY.equals(messageType))) {
            handleWakeUpSignal(agentName, messageType);
        }
    }

    /** True for our own thread_close / advisory_ready / review_ready / draft echoes (we publish these). */
    private boolean isOwnControlEcho(String agentName, String messageType) {
        return properties.agentName().equals(agentName) && OWN_CONTROL_ECHOES.contains(messageType);
    }

    /** The control messages the coordinator publishes and hears again: the close, the two wake-ups and the draft. */
    private static final Set<String> OWN_CONTROL_ECHOES =
            Set.of(MSG_THREAD_CLOSE, MSG_ADVISORY_READY, MSG_REVIEW_READY, RatifyText.MSG_DRAFT,
                    RecheckText.MSG_QUESTION_ASKED, RecheckText.MSG_QUESTION_ANSWERED,
            ReadingRound.MSG_READING_TASK);

    /** Dedup by messageId; an already-seen id is a redelivery to drop. */
    private boolean isDuplicateMessage(ThreadState state, JsonNode msg) {
        String messageId = JsonFields.text(msg, FIELD_MESSAGE_ID);
        return !messageId.isEmpty() && !state.seenMessageIds.add(messageId);
    }

    /** Capture the user query + primary channel from the first thread_start. */
    private void trackThreadStart(ThreadState state, JsonNode msg, String messageType, String channel) {
        if (MSG_THREAD_START.equals(messageType) && state.userQuery == null) {
            state.userQuery = extractUserQuery(msg);
            state.primaryChannel = channel.equals(CHANNEL_BROADCAST) ? CHANNEL_GENERAL : channel;
        }
    }

    /**
     * A thread_start that another publisher put on the bus (the dashboard's New
     * Discussion form publishes one as "human") moves the thread from SUBMITTED to
     * ADVISORY, the same edge {@link #orchestrate} takes for a question it starts
     * itself. Without it the thread waits in SUBMITTED, which has no automatic edge.
     * The coordinator's own thread_start finds its thread already past SUBMITTED.
     */
    private void takeUpExternalThreadStart(ThreadState state, JsonNode msg, String agentName,
            String messageType) {
        if (!MSG_THREAD_START.equals(messageType) || properties.agentName().equals(agentName)
                || state.phase != Phase.SUBMITTED) {
            return;
        }
        JsonNode meta = msg.path(FIELD_METADATA);
        if (!addressedToThisCrew(meta)) {
            log.debug("Thread {} thread_start from {} is for another crew or namespace; ignored",
                    state.threadId, agentName);
            return;
        }
        if (state.userQuery == null || state.userQuery.isBlank()) {
            log.debug("Thread {} thread_start from {} has a blank question; ignored", state.threadId, agentName);
            return;
        }
        String crew = JsonFields.text(meta, FIELD_CREW, natsProvider.scope().crew());
        state.crew = crew == null || crew.isBlank() ? null : crew;
        String conversationId = JsonFields.text(meta, FIELD_CONVERSATION_ID);
        state.conversationId = conversationId.isBlank() ? null : conversationId;
        enterAdvisory(state);
        events.get().opened(state, "external");
        spans.opened(state.threadId, state.crew, "external");
        enterPhase(state, MSG_THREAD_START);
        metrics.threadStarted();
        log.info("Thread {} started by {} -> ADVISORY phase", state.threadId, agentName);
    }

    /** A thread_start naming a crew or namespace other than this coordinator's is not ours. */
    private boolean addressedToThisCrew(JsonNode meta) {
        CrewScope scope = natsProvider.scope();
        return matchesOrAbsent(JsonFields.text(meta, FIELD_CREW), scope.crew())
                && matchesOrAbsent(JsonFields.text(meta, FIELD_NAMESPACE), scope.namespace());
    }

    private static boolean matchesOrAbsent(String claimed, String own) {
        return claimed.isBlank() || own == null || claimed.equals(own);
    }

    /**
     * Handle the external dashboard controls (stop / pause / resume) from another
     * agent. Returns true when the message was a control message (caller stops
     * further processing), false otherwise. Each control is a dedicated handler per
     * the dispatch-by-type rule.
     */
    private boolean handleExternalControl(ThreadState state, String threadId, String agentName,
            String messageType, boolean apply) {
        if (properties.agentName().equals(agentName)) return false;
        switch (messageType) {
            case MSG_STOP_REQUESTED -> applyIf(apply, () -> handleStopRequest(state, threadId, agentName));
            case MSG_THREAD_PAUSE -> applyIf(apply, () -> handlePauseRequest(state, threadId, agentName));
            case MSG_THREAD_RESUME -> applyIf(apply, () -> handleResumeRequest(state, threadId, agentName));
            default -> {
                return false;
            }
        }
        return true;
    }

    private static void applyIf(boolean apply, Runnable control) {
        if (apply) {
            control.run();
        }
    }

    /** A stop abandons the turn from every phase but CLOSED: there is nothing left to stop once the answer is out. */
    static boolean canStop(Phase phase) {
        return phase != Phase.CLOSED;
    }

    /** A pause is honored only from a live phase (not already paused/closed/synthesizing). */
    static boolean canPause(Phase phase) {
        return phase != Phase.PAUSED && phase != Phase.CLOSED && phase != Phase.SYNTHESIZING
                && phase != Phase.RATIFY;
    }

    /**
     * The phase a resume should restore, or null if the thread is not paused (resume
     * is a no-op). Restores the saved pre-pause phase, defaulting to EVALUATING.
     */
    static Phase resumeTarget(Phase current, Phase beforePause) {
        if (current != Phase.PAUSED) return null;
        return beforePause != null ? beforePause : Phase.EVALUATING;
    }

    /**
     * A person's stop abandons the turn: no synthesis, no draft, no ratification. The thread closes at
     * once with a text that says the person stopped it, and a synthesis or revision still running on
     * the llmExecutor drops its result when it finds the thread stopped. What the agents had published
     * stays in the thread and in the coordinator's log, so the trace keeps the partial work.
     */
    // Visible for testing
    void handleStopRequest(ThreadState state, String threadId, String agentName) {
        if (!state.markStopped()) {
            return;
        }
        log.info("Thread {} stop requested by {} - abandoning the turn from phase {}",
                threadId, agentName, state.phase);
        state.advisoryPending.set(false);
        try {
            closeThread(state, resolveChannel(state), STOPPED_ANSWER, OUTCOME_STOPPED);
        } catch (RuntimeException e) {
            // The close did not happen: the thread is open, so a repeated stop, the watchdog and a
            // synthesis still in flight may close it; none may be refused for a close that never was.
            state.stopped = false;
            log.warn("Thread {} could not be closed for the stop: {}", threadId, LogContent.reason(e));
        }
    }

    /** Dashboard "Pause": save the current phase; the phase-check skips PAUSED threads. */
    private void handlePauseRequest(ThreadState state, String threadId, String agentName) {
        Phase saved = state.pause();
        if (saved != null) {
            enterPhase(state, "pause");
            log.info("Thread {} paused by {} — saved phase {}", threadId, agentName, saved);
        }
    }

    /** Dashboard "Resume": restore the saved phase (default EVALUATING) and reset the clock. */
    private void handleResumeRequest(ThreadState state, String threadId, String agentName) {
        Phase restored = state.resume();
        if (restored != null) {
            enterPhase(state, "resume");
            log.info("Thread {} resumed by {} → {}", threadId, agentName, restored);
        }
    }

    /**
     * Track advisory metadata (technologies list) when an advisory message arrives.
     */
    private void trackAdvisoryMetadata(ThreadState state, JsonNode msg,
                                        String messageType, String content) {
        if (!MSG_ADVISORY.equals(messageType)) return;
        state.advisoryContent = content;
        if (msg.has(FIELD_METADATA) && msg.get(FIELD_METADATA).has(FIELD_TECHNOLOGIES)) {
            var techList = new ArrayList<String>();
            msg.get(FIELD_METADATA).get(FIELD_TECHNOLOGIES).forEach(n -> techList.add(n.asText()));
            state.advisoryTechnologies = new CopyOnWriteArrayList<>(techList);
        }
    }

    /**
     * Dispatch an agent signal to the appropriate handler: triaging, evaluating,
     * heartbeat, agree/contribution, concern, stand_aside/decline, or block. A
     * terminal signal is also recorded on the current phase's roster.
     */
    // Visible for testing
    void handleAgentSignal(ThreadState state, String agentName, String messageType,
                           String content, JsonNode msg) {
        progressed();
        // An answer counts only for a question still open to this agent; any other is a plain late signal.
        String answers = answeredQuestion(msg);
        boolean answering = !answers.isEmpty() && state.recheck.isOpenTo(answers, agentName);
        String applied = answering ? answerSignal(messageType) : messageType;
        boolean endsTurn = TurnSignals.endsPhaseTurn(applied, msg);
        String earlier = answering ? replaceEarlierVerdict(state, agentName, endsTurn, applied) : "";
        String now = verdictKind(applied, msg);
        Long awaitedUntil = state.pendingEvaluations.get(agentName);
        dispatchSignal(state, agentName, applied, content, msg);
        reengageOwners(state, agentName, namedDomains(applied, msg, answering), content, msg);
        if (endsTurn) {
            state.phaseRoster.get().recordTerminalSignal(agentName);
        }
        events.get().signalApplied(state, agentName, applied, answering ? msg : withoutAnswers(msg));
        if (endsTurn) {
            state.secondBrief.signalled(agentName, applied);
            SecondBrief.sideBySide(state);
            followRecheck(state, agentName, applied, content, answering ? answers : "", new VerdictMove(earlier, now));
            reading.signalled(state, agentName, applied, msg, awaitedUntil);
        } else {
            reading.working(state, agentName, msg);
        }
    }

    /**
     * An answer that ends the turn replaces the agent's earlier verdict, a failure does not. Returns the kind of
     * verdict the agent had, read before it is dropped.
     */
    private static String replaceEarlierVerdict(ThreadState state, String agent, boolean endsTurn, String applied) {
        String earlier = earlierVerdict(state, agent);
        if (endsTurn && !MSG_FAILURE.equals(applied)) {
            dropEarlierVerdict(state, agent);
        }
        return earlier;
    }

    /**
     * The kind of verdict {@code agent} had before it was asked again: agree, concern, block, stand_aside or
     * a declared kind; empty when it had none. Read before its earlier verdict is dropped.
     */
    // Visible for testing
    static String earlierVerdict(ThreadState state, String agent) {
        if (state.agreeSignals.containsKey(agent)) {
            return MSG_AGREE;
        }
        if (state.blockSignals.containsKey(agent)) {
            return DiscussionSubscriber.SIGNAL_BLOCK;
        }
        if (state.concernSignals.containsKey(agent)) {
            return MSG_CONCERN;
        }
        if (state.standAsideSignals.contains(agent)) {
            return DiscussionSubscriber.SIGNAL_STAND_ASIDE;
        }
        String declared = state.declaredSignals.get(agent);
        return declared == null ? "" : declared.substring(0, Math.max(0, declared.indexOf(':')));
    }

    /**
     * Whether an extra round changed the finding or the answer. A recheck changed it when the agent's verdict
     * moved to another kind (agree to concern, concern to agree, and so on); a re-convened agent changed it when
     * it came back with a concern or a block that differs from its earlier verdict, since agreeing, standing aside or
     * repeating its concern leaves the finding as it was.
     * A failure changes nothing: it is recorded as a failure.
     */
    // Visible for testing
    static boolean changedFinding(boolean reengaged, String earlier, String now) {
        if (MSG_FAILURE.equals(now) || earlier.equals(now)) {
            return false;
        }
        if (reengaged) {
            return MSG_CONCERN.equals(now) || DiscussionSubscriber.SIGNAL_BLOCK.equals(now);
        }
        return !earlier.isEmpty();
    }

    /** An agent's verdict kind before and after an extra round, a declared kind by its own name on both sides. */
    private record VerdictMove(String earlier, String now) {
    }

    /** The kind of verdict a signal applies: a declared kind's own name, otherwise the signal itself. */
    // Visible for testing
    static String verdictKind(String applied, JsonNode msg) {
        if (!SignalVerdicts.MSG_DECLARED.equals(applied) || msg == null) {
            return applied;
        }
        return msg.path(FIELD_METADATA).path(SignalVerdicts.FIELD_KIND).asText(applied);
    }

    /** {@code msg} without metadata.answers, so the log does not record a stale answer as a revision. */
    private static JsonNode withoutAnswers(JsonNode msg) {
        if (msg == null || !msg.path(FIELD_METADATA).has(RecheckText.FIELD_ANSWERS)) {
            return msg;
        }
        var copy = msg.deepCopy();
        ((ObjectNode) copy.path(FIELD_METADATA)).remove(RecheckText.FIELD_ANSWERS);
        return copy;
    }

    /** The clarifying question a signal answers ({@code metadata.answers}), or empty. */
    private static String answeredQuestion(JsonNode msg) {
        return msg == null ? "" : msg.path(FIELD_METADATA).path(RecheckText.FIELD_ANSWERS).asText("");
    }

    /** An agent answering a question cannot ask one back: its question counts as a concern. */
    private static String answerSignal(String messageType) {
        return SignalVerdicts.MSG_QUESTION.equals(messageType) ? MSG_CONCERN : messageType;
    }


    /** One kind of agent signal applied to a thread. */
    @FunctionalInterface
    private interface SignalHandler {
        void apply(ThreadState state, String agentName, String content, JsonNode msg);
    }

    private final ReadingRound reading = new ReadingRound(this);

    /**
     * The handler for each agent signal type; other message types (advisory, proposal, consent)
     * need no signal tracking.
     */
    private final Map<String, SignalHandler> signalHandlers = Map.ofEntries(
            Map.entry("triaging", (s, a, c, m) -> handleTriagingSignal(s, a)),
            Map.entry("evaluating", (s, a, c, m) -> handleEvaluatingSignal(s, a, m)),
            Map.entry("heartbeat", (s, a, c, m) -> handleHeartbeatSignal(s, a, m)),
            Map.entry(MSG_WAITING, (s, a, c, m) -> handleWaitingSignal(s, a, m)),
            Map.entry(MSG_AGREE, this::handleAgreeSignal),
            Map.entry(MSG_CONTRIBUTION, this::handleAgreeSignal),
            Map.entry(MSG_CONCERN, this::handleConcernSignal),
            Map.entry(MSG_STAND_ASIDE, (s, a, c, m) -> handleStandAsideSignal(s, a, m)),
            Map.entry(MSG_DECLINE, (s, a, c, m) -> handleStandAsideSignal(s, a, m)),
            Map.entry(MSG_FAILURE, this::handleFailureSignal),
            Map.entry(MSG_BLOCK, this::handleBlockSignal),
            Map.entry(SignalVerdicts.MSG_QUESTION, this::handleQuestionSignal),
            Map.entry(SignalVerdicts.MSG_DECLARED, this::handleDeclaredSignal));

    private void dispatchSignal(ThreadState state, String agentName, String messageType,
                                String content, JsonNode msg) {
        var handler = signalHandlers.get(messageType);
        if (handler != null) {
            handler.apply(state, agentName, content, msg);
        }
    }

    /**
     * Handle a {@code failure} signal published by an agent whose tool-loop
     * exhausted bounded retries (MCP timeout, OOM, tool unavailable, etc.).
     * Treats the agent as having completed its turn (clears from
     * pendingEvaluations so the coordinator doesn't wait), but records the
     * failure in {@code state.failureSignals} so GapDetector and the
     * dashboard can distinguish infrastructure gaps from missing-tooler
     * gaps. Records latency if the agent had a deadline (evaluating signal
     * preceded the failure) — same semantics as stand_aside.
     */
    private void handleFailureSignal(ThreadState state, String agentName, String content, JsonNode msg) {
        Long deadline = state.pendingEvaluations.remove(agentName);
        if (deadline != null) {
            recordLatencyFromSignal(agentName, msg, deadline);
        }
        metrics.setPendingEvaluations(state.pendingEvaluations.size());
        state.waitingAgents.remove(agentName);
        state.failureSignals.put(agentName, content);
        state.failureTypes.put(agentName, msg.path(FIELD_METADATA).path(MetaKeys.FAILURE_TYPE).asText(""));
        state.failureErrors.put(agentName, msg.path(FIELD_METADATA).path(MetaKeys.LAST_ERROR).asText(""));
        state.failedSources.addAll(failedSourceNames(msg));
        state.lastSignalReceived = Instant.now();
        log.info("Thread {} — agent {} reported failure ({})", state.threadId, agentName, LogContent.size(content));
        LogContent.debug(log, "Thread {} — agent {} failure: {}", state.threadId, agentName,
                truncate(content, LOG_PREVIEW_CHARS));
    }

    private void handleTriagingSignal(ThreadState state, String agentName) {
        // Agent is queued on the triage GPU — set a generous deadline so the
        // coordinator doesn't close the thread while agents wait in GPU queue.
        // This deadline will be replaced by the evaluating signal's tighter deadline
        // if the agent passes triage.
        long triageDeadline = System.currentTimeMillis()
                + (properties.triageModel().timeoutSeconds() * 1000L);
        state.pendingEvaluations.put(agentName, triageDeadline);
        metrics.setPendingEvaluations(state.pendingEvaluations.size());
        log.info("Agent {} is triaging (deadline {}s)",
                agentName, properties.triageModel().timeoutSeconds());
    }

    // The agent's heartbeat cadence (first beat 15s after evaluating, then every
    // 30s) — MUST match DiscussionSubscriber's startHeartbeat schedule.
    private static final long HEARTBEAT_INTERVAL_MS = 30_000L;

    // deadlineWindowMs is how long an evaluating/heartbeating agent gets before the
    // coordinator expires it. It is FLOORED at the heartbeat interval: a fast-P90
    // agent that is slow THIS round (e.g. an empty-first-turn retry that doubles
    // inference) still heartbeats, but if P90+grace were shorter than the heartbeat
    // interval the deadline would expire in the gap between beats and the agent be
    // wrongly failed. Flooring guarantees a
    // heartbeating agent always survives to its next beat.
    static long deadlineWindowMs(int expectedSeconds, long graceMs) {
        return Math.max(expectedSeconds * 1000L, HEARTBEAT_INTERVAL_MS) + graceMs;
    }

    private void handleEvaluatingSignal(ThreadState state, String agentName, JsonNode msg) {
        // Agent has passed triage and is about to call tools — update deadline
        // to the (heartbeat-floored) P90-based evaluation deadline.
        String server = expectedServer(agentName, msg);
        int expectedSeconds = latencyTracker.getExpectedSeconds(agentName, server);
        long deadline = System.currentTimeMillis() + deadlineWindowMs(expectedSeconds, evalGraceMs);
        state.pendingEvaluations.put(agentName, deadline);
        state.waitingAgents.remove(agentName);
        metrics.evaluatingSignalReceived();
        metrics.setPendingEvaluations(state.pendingEvaluations.size());
        log.info("Agent {} is evaluating on {}, expected deadline in {}s (P90 from history)",
                agentName, server, expectedSeconds);
    }

    private void handleHeartbeatSignal(ThreadState state, String agentName, JsonNode msg) {
        // Agent is still alive (queued on GPU or mid-inference). Refresh deadline
        // so the coordinator doesn't expire it while it waits for GPU access.
        if (state.pendingEvaluations.containsKey(agentName)) {
            String server = expectedServer(agentName, msg);
            int expectedSeconds = latencyTracker.getExpectedSeconds(agentName, server);
            long deadline = System.currentTimeMillis() + deadlineWindowMs(expectedSeconds, evalGraceMs);
            state.pendingEvaluations.put(agentName, deadline);
            log.info("Agent {} heartbeat — deadline refreshed (P90 {}s, floored to heartbeat cadence)",
                    agentName, expectedSeconds);
        }
    }

    private void handleAgreeSignal(ThreadState state, String agentName, String content, JsonNode msg) {
        // Terminal signal — clear pending slot and record latency
        Long deadline = state.pendingEvaluations.remove(agentName);
        recordLatencyFromSignal(agentName, msg, deadline);
        metrics.setPendingEvaluations(state.pendingEvaluations.size());
        // Detect researcher role from signal metadata
        if (msg.has(FIELD_METADATA) && msg.get(FIELD_METADATA).has(FIELD_ROLE)
                && ROLE_RESEARCHER.equals(msg.get(FIELD_METADATA).get(FIELD_ROLE).asText())) {
            state.researcherAgents.add(agentName);
        }
        state.waitingAgents.remove(agentName);
        state.agreeSignals.put(agentName, content);
        state.lastSignalReceived = Instant.now();
    }

    private void handleConcernSignal(ThreadState state, String agentName, String content, JsonNode msg) {
        Long deadline = state.pendingEvaluations.remove(agentName);
        recordLatencyFromSignal(agentName, msg, deadline);
        metrics.setPendingEvaluations(state.pendingEvaluations.size());
        state.waitingAgents.remove(agentName);
        state.concernSignals.put(agentName, content);
        state.lastSignalReceived = Instant.now();
    }

    private void handleStandAsideSignal(ThreadState state, String agentName, JsonNode msg) {
        Long deadline = state.pendingEvaluations.remove(agentName);
        // Only record latency when stand_aside follows an evaluating signal
        // (i.e., agent did real work but found nothing to add after tool calls).
        // Stand-asides from triage failures have no evaluating predecessor — skip.
        if (deadline != null) {
            recordLatencyFromSignal(agentName, msg, deadline);
        }
        metrics.setPendingEvaluations(state.pendingEvaluations.size());
        state.waitingAgents.remove(agentName);
        state.standAsideSignals.add(agentName);
        recordCapacityReason(state, agentName, msg);
        state.lastSignalReceived = Instant.now();
    }

    /**
     * An agent is waiting for GPU capacity. Remember the model it waits for (so a
     * synthesis that finds no contribution can say the accelerators were busy) and keep
     * its deadline alive like a heartbeat.
     */
    private void handleWaitingSignal(ThreadState state, String agentName, JsonNode msg) {
        String model = msg.path(FIELD_METADATA).path("model").asText("");
        state.waitingAgents.put(agentName, model);
        handleHeartbeatSignal(state, agentName, msg);
        log.info("Thread {} - agent {} is waiting for an accelerator for {}", state.threadId, agentName, model);
    }

    /** True for the stand-aside reasons that mean an agent could not get an accelerator. */
    static boolean isCapacityReason(String reason) {
        return CAPACITY_REASONS.contains(reason);
    }

    /**
     * Record a stand-aside's capacity reason ({@code accelerator-busy}, or its deprecated old
     * value {@code gpu-busy} from an older publisher, {@code model-too-large}
     * or {@code prompt-too-large}) and, for model-too-large, the model no accelerator can hold.
     * The old value is recorded under its current name.
     * Stand-asides without one of these reasons are ordinary and record nothing.
     */
    // Visible for testing
    static void recordCapacityReason(ThreadState state, String agentName, JsonNode msg) {
        JsonNode meta = msg == null ? null : msg.path(FIELD_METADATA);
        String reason = meta == null ? "" : meta.path(FIELD_REASON).asText("");
        if (!CAPACITY_REASONS.contains(reason)) {
            return;
        }
        state.capacityStandAsides.put(agentName, ai.kubemoot.agent.modelserver.NoFitException.canonicalReason(reason));
        String model = meta.path("model").asText("");
        if (REASON_MODEL_TOO_LARGE.equals(reason) && !model.isEmpty()) {
            state.tooLargeModels.add(model);
        }
    }

    private void handleBlockSignal(ThreadState state, String agentName, String content, JsonNode msg) {
        Long deadline = state.pendingEvaluations.remove(agentName);
        recordLatencyFromSignal(agentName, msg, deadline);
        metrics.setPendingEvaluations(state.pendingEvaluations.size());
        state.waitingAgents.remove(agentName);
        state.blockSignals.put(agentName, content);
        state.lastSignalReceived = Instant.now();
    }

    // --- the clarifying-question round ---

    /** The archetype's recheck rounds, 1 when it sets none, kept between 0 and 5 as the CRD allows. */
    static int recheckRounds(Optional<Integer> declared) {
        int rounds = declared.orElse(1);
        return Math.max(0, Math.min(5, rounds));
    }

    /**
     * An agent asks the agent that made a finding to recheck it. Its turn is open until it signals
     * again, so it stays on the phase's roster unsignalled. With a round left and a known target the
     * question is relayed to the target, which becomes pending; otherwise the question is the
     * asker's concern and its turn ends.
     */
    private void handleQuestionSignal(ThreadState state, String asker, String content, JsonNode msg) {
        JsonNode meta = msg.path(FIELD_METADATA);
        String target = meta.path(SignalVerdicts.FIELD_TO).asText("");
        String text = meta.path(SignalVerdicts.FIELD_STATEMENT).asText(content);
        // An asker whose earlier question was answered is done with it once it asks again.
        state.recheck.settle(asker);
        state.pendingEvaluations.remove(asker);
        state.waitingAgents.remove(asker);
        state.lastSignalReceived = Instant.now();
        var decision = decideQuestion(state, asker, target, text, concernFinding(meta, content));
        var question = decision.question();
        if (!decision.relayed()) {
            log.info("Thread {} - {} asked {}; not relayed ({}), recorded as a concern", state.threadId, asker,
                    target, decision.refusal().id());
            recordQuestionAsConcern(state, question, decision.refusal().text());
            events.get().questionAsked(state, question, decision.refusal(), 0L);
            return;
        }
        log.info("Thread {} - {} asked {} to recheck; relaying the question", state.threadId, asker, target);
        relayQuestion(state, question, () -> RecheckText.relayed(asker, target, question.text()));
    }

    /** Opens the target's deadline, logs the question as relayed and publishes {@code text} to the target. */
    private void relayQuestion(ThreadState state, RecheckState.Question question,
                               java.util.function.Supplier<String> words) {
        String text;
        try {
            text = words.get();
        } catch (RuntimeException e) {
            // The words of the relay are prompt files. Without them the question is not asked, and the
            // asker's doubt stands as its concern with the reason: no wording of the runtime's own is sent.
            relayUnwritten(state, question, e);
            return;
        }
        long deadline = openTurnDeadline(state, question.target());
        if (events.get().questionAsked(state, question, null, deadline)) {
            publishRecheckMessage(state, RecheckText.MSG_QUESTION_ASKED, question.target(), text, question);
        }
    }

    /** A question whose words cannot be written is dropped: its asker's concern stands, and the reason is logged. */
    private void relayUnwritten(ThreadState state, RecheckState.Question question, RuntimeException e) {
        log.warn("Thread {} - the question from {} to {} cannot be written: {}", state.threadId, question.asker(),
                question.target(), LogContent.reason(e));
        // The log holds the question and then its failed answer, so a restarted coordinator rebuilds the
        // same concern; the target was never woken and nothing was sent to it.
        // abandonQuestions ends every open question to this target, which is right: they were all written from
        // the same files, so each one is missing the same words.
        if (events.get().questionAsked(state, question, null, 0L)) {
            String reason = "the question could not be relayed because its words could not be read from the prompt files: "
                    + LogContent.reason(e);
            endQuestionsTo(state, question.target(), reason, reason);
        }
    }

    /**
     * The whole content of a concern that was published as a question (a concern naming the agent
     * it doubts), so it can stand as it was said when no recheck happens; empty for a plain question.
     */
    private static String concernFinding(JsonNode meta, String content) {
        boolean concern = SignalEffect.of(meta.path(SignalVerdicts.FIELD_KIND).asText("")) == SignalEffect.CONCERN;
        return concern && content != null ? content : "";
    }

    /**
     * Findings are rechecked only while the crew gathers and reviews them: a question in any other
     * phase (synthesis, ratification, a closed or paused thread) is refused, so no round opens that
     * nothing would close.
     */
    private RecheckState.Decision decideQuestion(ThreadState state, String asker, String target, String text,
                                                 String finding) {
        String prefix = state.threadId + "/" + state.trace.round();
        if (state.phase != Phase.EVALUATING && state.phase != Phase.REVIEW) {
            return state.recheck.refuse(prefix, asker, target, text, finding, RecheckState.Refusal.PHASE);
        }
        return state.recheck.ask(prefix, asker, target, text, finding, recheckMaxRounds, questionTargets(state));
    }

    /** The agents a question may name: the crew's toolers and analysts, and every agent that took part in the thread. */
    private Set<String> questionTargets(ThreadState state) {
        var targets = new HashSet<>(crewAgentNames());
        targets.addAll(state.agreeSignals.keySet());
        targets.addAll(state.concernSignals.keySet());
        targets.addAll(state.blockSignals.keySet());
        targets.addAll(state.standAsideSignals);
        targets.addAll(state.failureSignals.keySet());
        if (state.innerCircle != null) {
            targets.addAll(state.innerCircle);
        }
        targets.remove(properties.agentName());
        return targets;
    }

    /**
     * A concern or question that names the domains it touches re-convenes their owners: each agent that
     * declares a named domain and stood aside or never took part is asked once to answer the concern, with
     * the concern as its brief. It contributes or says why it cannot, which closes the concern; nobody is
     * woken with the answer. Bounded: never the agent that raised the concern or the one it addressed
     * (that one is already asked to recheck), and an owner at most once, so the crew's size is the bound. The thread waits on the owner's signal; its
     * deadline is the safety net. An agent answering a question does not re-convene anyone.
     */
    private void reengageOwners(ThreadState state, String author, List<String> named, String content, JsonNode msg) {
        if (named.isEmpty() || (state.phase != Phase.EVALUATING && state.phase != Phase.REVIEW)) {
            return;
        }
        var owners = Reengagement.owners(crewResumes(), named, reengageable(state, author,
                msg.path(FIELD_METADATA).path(SignalVerdicts.FIELD_TO).asText("")));
        for (String owner : owners) {
            String prefix = state.threadId + "/" + state.trace.round();
            var question = state.recheck.reengage(prefix, author, owner, content);
            if (question != null) {
                relayReengagement(state, question, content);
            }
        }
    }

    /** The domains a concern or question names; empty for any other signal and for an answer to a question. */
    // Visible for testing
    static List<String> namedDomains(String messageType, JsonNode msg, boolean answering) {
        var named = new ArrayList<String>();
        JsonNode meta = msg == null ? null : msg.path(FIELD_METADATA);
        if (answering || meta == null || !raisesDoubt(messageType) || wakesNobody(messageType, meta)) {
            return named;
        }
        JsonNode domains = meta.path(SignalVerdicts.FIELD_DOMAINS);
        if (domains.isArray()) {
            domains.forEach(n -> named.add(n.asText("").strip()));
            named.removeIf(String::isEmpty);
        }
        return named;
    }

    private static boolean raisesDoubt(String messageType) {
        return MSG_CONCERN.equals(messageType) || SignalVerdicts.MSG_QUESTION.equals(messageType);
    }

    /** A concern that names no claim and no contradicting evidence is the reviewer's note: it wakes nobody. */
    private static boolean wakesNobody(String messageType, JsonNode meta) {
        return isConcern(messageType, meta) && !SignalVerdicts.namesDoubt(meta);
    }

    /** True when the signal is a concern, whether published as one or as the question a concern that names an agent becomes. */
    private static boolean isConcern(String messageType, JsonNode meta) {
        return MSG_CONCERN.equals(messageType) || (meta != null
                && SignalEffect.of(meta.path(SignalVerdicts.FIELD_KIND).asText("")) == SignalEffect.CONCERN);
    }

    private void relayReengagement(ThreadState state, RecheckState.Question question, String content) {
        log.info("Thread {} - {} raised a concern in {}'s domain; re-convening it", state.threadId, question.asker(),
                question.target());
        relayQuestion(state, question, () -> RecheckText.reengaged(question.asker(), question.target(), content));
    }

    /**
     * The agents a concern may re-convene: the crew's toolers and analysts that stood aside or never took
     * part, leaving out the concern's author, the agent it addressed and any agent pending, failed or that
     * has weighed in. While the crew is still gathering, the analysts are left to the review, which
     * convenes them by their declared domains.
     */
    private Set<String> reengageable(ThreadState state, String author, String addressed) {
        var candidates = new HashSet<>(crewAgentNames());
        candidates.remove(properties.agentName());
        candidates.remove(author);
        candidates.remove(addressed);
        candidates.removeAll(state.agreeSignals.keySet());
        candidates.removeAll(state.concernSignals.keySet());
        candidates.removeAll(state.blockSignals.keySet());
        candidates.removeAll(state.failureSignals.keySet());
        candidates.removeAll(state.pendingEvaluations.keySet());
        if (state.phase == Phase.EVALUATING) {
            candidates.removeAll(analystNamesFromResumes());
        }
        return candidates;
    }

    /** The crew's resumes, or null when they cannot be read. */
    private JsonNode crewResumes() {
        return readResumes(loadCrewResumes());
    }

    /** The resumes in a crew resumes JSON array, or null when it is absent or cannot be read. */
    private JsonNode readResumes(String raw) {
        try {
            return raw == null || raw.isBlank() ? null : mapper.readTree(raw);
        } catch (com.fasterxml.jackson.core.JsonProcessingException e) {
            log.warn("Could not read the crew resumes: {}", LogContent.reason(e));
            return null;
        }
    }

    /**
     * A signal that ended an agent's turn moves the round on: an answer wakes its asker (or, when
     * the recheck failed, leaves the question as the asker's concern), and an asker's signal after
     * the answer settles its question.
     */
    private void followRecheck(ThreadState state, String agent, String signal, String content, String answers,
                               VerdictMove move) {
        if (!answers.isEmpty()) {
            answerQuestion(state, agent, signal, content, answers, move);
        } else if (MSG_FAILURE.equals(signal)) {
            // A failed agent answers nothing and waits for nothing: the questions it was asked are
            // its askers' concerns, and the ones it asked are dropped (the reducer does the same).
            abandonQuestions(state, agent, "it failed");
        } else if (state.recheck.awaitsAnswerFrom(agent)) {
            // A late signal from its earlier run: its recheck is still owed, so it stays pending.
            openTurnDeadline(state, agent);
        }
        if (state.recheck.settle(agent) != null) {
            log.info("Thread {} - {} signalled {} after its question was answered", state.threadId, agent, signal);
        }
    }

    private void answerQuestion(ThreadState state, String agent, String signal, String content, String questionId,
                                VerdictMove move) {
        var question = state.recheck.answer(questionId, agent, signal, content);
        if (question == null) {
            log.debug("Thread {} - {} answered question {}, which is not open", state.threadId, agent, questionId);
            return;
        }
        if (changedFinding(question.reengaged(), move.earlier(), move.now())) {
            state.recheck.markChanged(questionId);
            log.info("Thread {} - the extra round {} changed the finding: {} went from '{}' to {}", state.threadId,
                    questionId, agent, move.earlier().isEmpty() ? "nothing" : move.earlier(), move.now());
        }
        if (question.reengaged()) {
            log.info("Thread {} - {} answered the concern {} raised in its domain ({})", state.threadId, agent,
                    question.asker(), signal);
            events.get().questionAnswered(state, question, 0L,
                    MSG_FAILURE.equals(signal) ? agent + " could not answer" : "");
            return;
        }
        if (MSG_FAILURE.equals(signal)) {
            String why = agent + " could not recheck";
            recordQuestionAsConcern(state, question, why);
            events.get().questionAnswered(state, question, 0L, why);
            return;
        }
        wakeAsker(state, agent, signal, content, question);
    }

    /**
     * The revised finding wakes the asker. Its words are a prompt file: when it cannot be read nothing is
     * sent, and the asker's doubt stands as its concern, logged as the question's failed answer.
     */
    private void wakeAsker(ThreadState state, String agent, String signal, String content,
                           RecheckState.Question question) {
        String revised;
        try {
            revised = RecheckText.answered(question.asker(), agent, content);
        } catch (RuntimeException e) {
            String why = "the answer could not be relayed: " + LogContent.reason(e);
            log.warn("Thread {} - {} rechecked, and the asker {} cannot be woken: {}", state.threadId, agent,
                    question.asker(), LogContent.reason(e));
            recordQuestionAsConcern(state, question, why);
            events.get().questionAnswered(state, question.answered(MSG_FAILURE, why), 0L, why);
            return;
        }
        long deadline = openTurnDeadline(state, question.asker());
        log.info("Thread {} - {} rechecked ({}); waking {} with the revised finding", state.threadId, agent, signal,
                question.asker());
        if (events.get().questionAnswered(state, question, deadline, "")) {
            publishRecheckMessage(state, RecheckText.MSG_QUESTION_ANSWERED, question.asker(), revised, question);
        }
    }

    /**
     * The agent woken for a turn of its own (a recheck, a reading) is pending from now until the deadline a triaging agent gets:
     * it starts with no triage, publishes {@code evaluating} at once (which sets its P90 deadline)
     * and heartbeats while it works, as in any phase. Returns the deadline.
     */
    long openTurnDeadline(ThreadState state, String agent) {
        long deadline = turnDeadline();
        state.pendingEvaluations.put(agent, deadline);
        metrics.setPendingEvaluations(state.pendingEvaluations.size());
        return deadline;
    }

    /** Until when a turn that starts now is awaited before its first sign of life. */
    long turnDeadline() {
        return System.currentTimeMillis() + properties.triageModel().timeoutSeconds() * 1000L;
    }

    /**
     * The questions an agent that missed its deadline was asked stand as their askers' concerns,
     * logged as a failed answer so a restarted coordinator rebuilds the same concern.
     */
    private void abandonQuestions(ThreadState state, String agent, String why) {
        endQuestionsTo(state, agent, why, agent + " did not answer: " + why);
    }

    /** Ends every open question to {@code agent}: each asker's concern stands with {@code reason}. */
    private void endQuestionsTo(ThreadState state, String agent, String why, String reason) {
        for (var question : state.recheck.abandonedBy(agent)) {
            if (!question.reengaged()) {
                recordQuestionAsConcern(state, question, reason);
            }
            events.get().questionAnswered(state, question.answered(MSG_FAILURE, why), 0L, reason);
        }
    }

    /**
     * A question that was not relayed, or not answered, is the asker's concern: the doubt stands
     * on the table for the synthesis, and the asker's turn ends.
     */
    private void recordQuestionAsConcern(ThreadState state, RecheckState.Question question, String why) {
        String asker = question.asker();
        String concern = RecheckText.unansweredConcern(question.target(), question.text(), question.finding(), why);
        state.concernSignals.merge(asker, concern, (earlier, added) -> earlier + "\n\n" + added);
        state.recheck.settle(asker);
        state.pendingEvaluations.remove(asker);
        state.phaseRoster.get().recordTerminalSignal(asker);
        state.lastSignalReceived = Instant.now();
        metrics.setPendingEvaluations(state.pendingEvaluations.size());
    }

    /**
     * A revised finding replaces the agent's earlier one: its earlier verdict leaves the signal
     * tallies (the new one is applied next), and its earlier findings in the thread are marked
     * replaced. The bus keeps both, so the transcript shows the exchange.
     */
    private static void dropEarlierVerdict(ThreadState state, String agent) {
        state.agreeSignals.remove(agent);
        state.concernSignals.remove(agent);
        state.blockSignals.remove(agent);
        state.standAsideSignals.remove(agent);
        state.declaredSignals.remove(agent);
        var messages = state.messages;
        for (int i = 0; i < messages.size() - 1; i++) {
            var m = messages.get(i);
            if (agent.equals(m.agentName()) && !m.replaced() && FINDING_TYPES.contains(m.messageType())) {
                messages.set(i, m.asReplaced());
            }
        }
    }

    /** The message types that carry an agent's finding, the ones a recheck replaces. */
    private static final Set<String> FINDING_TYPES = Set.of(MSG_AGREE, MSG_CONTRIBUTION, MSG_CONCERN, MSG_BLOCK,
            SignalVerdicts.MSG_DECLARED);

    /** A declared kind the runtime has no phase logic for: recorded for the synthesis, and terminal when declared so. */
    private void handleDeclaredSignal(ThreadState state, String agentName, String content, JsonNode msg) {
        String kind = msg.path(FIELD_METADATA).path(SignalVerdicts.FIELD_KIND).asText(KEY_SIGNAL);
        state.declaredSignals.put(agentName, kind + ": " + content);
        if (TurnSignals.endsPhaseTurn(SignalVerdicts.MSG_DECLARED, msg)) {
            state.pendingEvaluations.remove(agentName);
            state.waitingAgents.remove(agentName);
            metrics.setPendingEvaluations(state.pendingEvaluations.size());
        }
        state.lastSignalReceived = Instant.now();
    }

    /**
     * Publishes a message of the round to one agent: the relayed question to its target, or the
     * answer to its asker.
     */
    private void publishRecheckMessage(ThreadState state, String messageType, String recipient, String content,
                                       RecheckState.Question question) {
        var metadata = new HashMap<String, Object>();
        metadata.put(RecheckText.FIELD_QUESTION_ID, question.id());
        metadata.put(RecheckText.FIELD_ASKED_BY, question.asker());
        metadata.put(RecheckText.FIELD_ANSWERED_BY, question.target());
        metadata.put(SignalVerdicts.FIELD_STATEMENT, question.text());
        if (question.reengaged()) {
            metadata.put(RecheckText.FIELD_REENGAGED, true);
        }
        String event = RecheckText.MSG_QUESTION_ASKED.equals(messageType)
                ? CoordinatorEvent.QUESTION_ASKED : CoordinatorEvent.QUESTION_ANSWERED;
        publishDirected(state, recipient, messageType, content, metadata,
                events.get().messageId(state, event, messageType));
    }

    /**
     * Publishes a message that wakes one agent for a turn of its own: the inner circle names only
     * {@code recipient}. {@code derivedId} is the message's id, or null for a random one.
     */
    void publishDirected(ThreadState state, String recipient, String messageType, String content,
                         Map<String, Object> extra, String derivedId) {
        try {
            var conn = natsProvider.getConnection();
            if (conn == null) return;
            var metadata = new HashMap<>(extra);
            metadata.put(FIELD_USER_QUERY, state.userQuery);
            metadata.put(FIELD_INNER_CIRCLE, List.of(recipient));
            var message = Map.of(
                    FIELD_MESSAGE_ID, DerivedIds.idOrRandom(derivedId),
                    FIELD_THREAD_ID, state.threadId,
                    FIELD_AGENT_NAME, properties.agentName(),
                    FIELD_MESSAGE_TYPE, messageType,
                    FIELD_CONTENT, content,
                    FIELD_CHANNEL, CHANNEL_BROADCAST,
                    FIELD_TIMESTAMP, Instant.now().toString(),
                    FIELD_METADATA, metadata);
            DerivedIds.publish(conn, broadcastSubject(state.crew, state.threadId), mapper.writeValueAsBytes(message),
                    derivedId);
        } catch (Exception e) {
            log.warn("Failed to publish {} for thread {}: {}", messageType, state.threadId, LogContent.reason(e));
        }
    }

    /** What opens every stored key of the thread. */
    String keyPrefix(ThreadState state) {
        return DiscussionArtifacts.threadPrefix(natsProvider.scope(), state.threadId);
    }

    /** The unread groups of the thread, without those a reader has read. */
    List<UnreadResults.Unread> unreadGroups(ThreadState state) {
        return UnreadResults.unread(state.messages, () -> storedSource(state), Set.of(), state.readings.readKeys());
    }

    /** The coordinator's model call for a decision of the thread; recorded on its receipt. */
    String decisionCall(ThreadState state, String prompt) {
        var result = chatService.simpleLlmCallWithTokens(systemPromptFor(state), prompt);
        recordPlacedCall(state, PHASE_READING, result);
        state.addSelectionTokens(result.inputTokens(), result.outputTokens());
        return result.text();
    }

    /**
     * SYNTHESIZING to EVALUATING for a second brief: the phase waits for the asked agents alone, and the
     * review is convened again after it. False when the thread no longer synthesizes, was stopped or is
     * closing, when its one second brief is spent, or when another coordinator owns it.
     */
    boolean enterSecondGathering(ThreadState state, List<SecondBriefState.Ask> asks,
                                 ChatService.SimpleLlmResult result) {
        if (!state.claimSecondGathering(() -> prepareSecondGathering(state, asks, result))) {
            log.warn("Thread {} - a second brief was dropped (phase {}, stopped {})", state.threadId,
                    state.phase, state.stopped);
            return false;
        }
        boolean logged = events.get().briefedAgain(state);
        if (logged) {
            enterPhase(state, SecondBrief.REASON);
        }
        return logged;
    }

    /** What the second gathering waits for, set before its phase shows; false when the bound is spent. */
    private boolean prepareSecondGathering(ThreadState state, List<SecondBriefState.Ask> asks,
                                           ChatService.SimpleLlmResult result) {
        if (!state.secondBrief.claim(asks, result.inputTokens(), result.outputTokens())) {
            return false;
        }
        SecondBrief.keepEarlierReports(state);
        var agents = asks.stream().map(SecondBriefState.Ask::agent).toList();
        log.info("Thread {} → EVALUATING: the coordinator briefs {} again", state.threadId, agents);
        state.pendingEvaluations.clear();
        state.phaseRoster.set(PhaseRoster.of(agents));
        agents.forEach(agent -> openTurnDeadline(state, agent));
        state.reviewSecondPass.set(List.of());
        state.reviewFirstPass.set(List.of());
        state.reviewSkipped = null;
        return true;
    }

    /** A restarted coordinator sends again the second briefs still awaited. */
    void resumeSecondBrief(ThreadState state) {
        secondBrief.resume(state);
    }

    /** What the hard ceiling allows for a second brief: the gathering, its review and a second synthesis. */
    private long secondBriefBudgetSeconds() {
        return (long) properties.triageModel().timeoutSeconds() + evaluationTimeoutSeconds + reviewTimeoutSeconds
                + synthesisTimeoutSeconds;
    }

    /** A restarted coordinator takes up the readings its log holds open. */
    void resumeReadings(ThreadState state) {
        reading.resume(state);
    }

    /**
     * Handle human reply on a closed thread — reopen to EVALUATING phase
     * and clear all previous signals.
     */
    // Visible for testing
    void handleThreadReopen(ThreadState state, String threadId,
                            String messageType, String agentName) {
        if (state.phase != Phase.CLOSED || !"reply".equals(messageType) || !"human".equals(agentName)
                || !leases.get().acquire(threadId)) {
            return;
        }
        // The roster resets before the phase flips, so the phase checker never sees
        // EVALUATING with the previous round's fully signalled roster.
        state.phaseRoster.set(PhaseRoster.unknown());
        state.phase = Phase.EVALUATING;
        state.phaseStarted = Instant.now();
        state.reopenedAt = state.phaseStarted;
        state.agreeSignals.clear();
        state.concernSignals.clear();
        state.standAsideSignals.clear();
        state.blockSignals.clear();
        state.failureSignals.clear();
        state.failureTypes.clear();
        state.failureErrors.clear();
        state.failureCause = null;
        state.failedSources.clear();
        state.clearCapacitySignals();
        state.researcherAgents.clear();
        state.pendingEvaluations.clear();
        state.ratify.reset();
        state.recheck.reset();
        state.readings.newQuestion();
        state.secondBrief.reset();
        state.declaredSignals.clear();
        state.reviewSecondPass.set(List.of());
        state.reviewFirstPass.set(List.of());
        state.stopped = false;
        state.receipt.startRound(state.phaseStarted);
        events.get().reopened(state);
        log.info("Thread {} reopened by human reply → EVALUATING", threadId);
    }

    /**
     * Drive phase transitions based on signals AND timeouts.
     *
     * Signal-driven: transitions happen as soon as responses settle, not when
     * arbitrary timeouts expire. Timeouts are safety nets, not the primary driver.
     */
    // Visible for testing
    void checkPhaseTransitions() {
        var now = Instant.now();

        // Each thread's check runs on the llmExecutor: a close can wait out a NATS outage, and that
        // must not hold a scheduler thread the other threads' checks and the leases share. The
        // transitioning flag keeps one check per thread at a time.
        for (var entry : threads.entrySet()) {
            var state = entry.getValue();
            // One check per thread is queued or running at a time; a tick that finds one skips the thread.
            if (!state.checkQueued.compareAndSet(false, true)) {
                continue;
            }
            try {
                llmExecutor.execute(() -> {
                    try (var ignored = spans.inThread(state.threadId)) {
                        checkThreadTransition(state, now);
                    } finally {
                        state.checkQueued.set(false);
                    }
                });
            } catch (RejectedExecutionException e) {
                state.checkQueued.set(false);
                return; // shutting down
            }
        }
    }

    // Visible for testing
    void checkThreadTransition(ThreadState state, Instant now) {
        // Another coordinator owns a fenced thread, or this one's lease on it lapsed: it does nothing more for it.
        if (notOurs(state)) {
            completeFenced(state);
            return;
        }
        // Hard-ceiling backstop FIRST, before the phase table: a discussion must
        // ALWAYS reach a terminal state. This catches threads stuck in ANY phase -
        // including SYNTHESIZING and any phase with no auto edge - that the normal
        // per-phase settles failed to conclude (a missed transition, a hung LLM
        // call, dirty NATS state, a rogue agent). See [[Discussion Request Pump Can Wedge a Crew]].
        if (forceCloseIfOverCeiling(state, now)) {
            return;
        }

        // The transition table IS the phase machine: a phase absent from it has
        // no automatic edge. SUBMITTED waits for thread_start, PAUSED for
        // thread_resume, SYNTHESIZING/CLOSED are terminal/event-driven. Only
        // ADVISORY, EVALUATING, and REVIEW auto-advance here.
        var rule = autoTransitions.get(state.phase);
        if (rule == null || !state.transitioning.compareAndSet(false, true)) {
            return;
        }
        try {
            long elapsed = Duration.between(state.phaseStarted, now).getSeconds();
            rule.advance(state, now, elapsed);
        } finally {
            state.transitioning.set(false);
        }
    }

    // Margin added on top of the phase budgets + cold-start grace to derive the
    // hard ceiling. Generous so the backstop NEVER fires on a healthy discussion
    // (even a cold, slow-GPU one); it exists only for the stuck/rogue case.
    private static final int HARD_CEILING_MARGIN_SECONDS = 180;

    /**
     * Hard backstop ceiling for a single discussion, in seconds. The per-phase
     * settles are the normal path and always conclude first; this bound exists only
     * to guarantee a stuck discussion still terminates. Computed from the phase
     * budgets + the eval cold-start grace + a generous margin so it scales with
     * config and never trips a legitimate run. Visible for testing.
     */
    long hardCeilingSeconds() {
        return (long) COLD_START_GRACE_SECONDS // NOSONAR S1905: deliberate widening so the int sum below is computed in long arithmetic (no overflow)
                + advisoryTimeoutSeconds + evaluationTimeoutSeconds
                + reviewTimeoutSeconds + synthesisTimeoutSeconds
                + ratifyBudgetSeconds()
                + HARD_CEILING_MARGIN_SECONDS;
    }

    /**
     * The "adult in the room": guarantee every discussion reaches a terminal state.
     * Returns true when the thread is already terminal OR was force-closed here (the
     * caller then skips further phase processing for it this tick).
     *
     * A discussion that overruns {@link #hardCeilingSeconds()} - because a phase
     * transition was missed, an LLM call hung, the NATS state was dirty, or an agent
     * went rogue - is force-closed with a (salvaged-if-possible) failure synthesis.
     * We publish thread_close so the caller still receives a {@code done} event, and
     * complete the pending future so the request pump unblocks immediately instead of
     * waiting out the orchestrate budget. The normal path never reaches here.
     * See [[Discussion Request Pump Can Wedge a Crew]].
     */
    boolean forceCloseIfOverCeiling(ThreadState state, Instant now) {
        if (state.phase == Phase.CLOSED) return true;
        // PAUSED is a deliberate human suspension; cleanupOldThreads reaps abandoned
        // pauses. Don't force-close a paused discussion.
        if (state.phase == Phase.PAUSED) return false;
        long age = Duration.between(state.questionStarted(), now).getSeconds();
        long ceiling = hardCeilingSeconds() + (state.readings.decided() ? readingBudgetSeconds() : 0)
                + (state.secondBrief.taken() ? secondBriefBudgetSeconds() : 0);
        if (age <= ceiling) return false;
        if (!state.transitioning.compareAndSet(false, true)) return true; // another sweep owns it
        try {
            if (state.phase == Phase.CLOSED) return true; // closed normally between checks
            log.warn("Thread {} exceeded hard ceiling ({}s, phase={}) - force-closing so the "
                    + "discussion never hangs", state.threadId, age, state.phase);
            state.advisoryPending.set(false);
            metrics.threadTimedOut();
            // Funnel through the one terminal-close path so a ceiling-terminated thread
            // gets the same synthesis + thread_close + threadCompleted metric + future
            // completion as a normal close - it must not be a divergent copy.
            closeThread(state, resolveChannel(state), ceilingAnswer(state), ceilingOutcome(state));
        } finally {
            state.transitioning.set(false);
        }
        return true;
    }

    /**
     * The per-thread discussion phase machine, as DATA. Each entry maps a phase to
     * how the periodic checker advances a thread OUT of it; phases absent from the
     * table have no automatic edge. One settle implementation ({@link #settlePhase})
     * backs EVALUATING and REVIEW so they cannot drift apart (the analyst-drop bug
     * was two hand-coded settle copies diverging).
     *
     * Full lifecycle (auto = this table; event = NATS message handlers):
     * <pre>
     *   SUBMITTED    --thread_start (event)----------> ADVISORY
     *   ADVISORY     --auto------------------------->  EVALUATING   (advisory generated inline)
     *   EVALUATING   --auto: settle---------------->   REVIEW       (roster settled OR fast-path)
     *   REVIEW       --auto: settle---------------->   SYNTHESIZING (roster settled; no fast-path)
     *   SYNTHESIZING --draft complete (event)------>   RATIFY       (CLOSED when ratify is off or nobody contributed)
     *   RATIFY       --auto: roster answered-------->  CLOSED       (or a revision and a next round)
     *   any\{SYNTHESIZING,CLOSED} --thread_pause (event)--> PAUSED
     *   PAUSED       --thread_resume (event)-------->   {phaseBeforePause}
     *   any\{CLOSED}        --stop_requested (event)--> CLOSED (the turn is abandoned, not answered)
     * </pre>
     * See [[Discussion Phase Lifecycle as Explicit State Machine]].
     */
    private Map<Phase, PhaseRule> buildAutoTransitions() {
        var table = new EnumMap<Phase, PhaseRule>(Phase.class);
        // ADVISORY: advance immediately; the async LLM call in transitionToEvaluating
        // publishes the advisory + advisory_ready when complete.
        table.put(Phase.ADVISORY, (state, now, elapsed) -> transitionToEvaluating(state));
        // EVALUATING: roster-gated settle with a cold-start grace and the
        // sufficient-consensus fast path; advances to REVIEW.
        table.put(Phase.EVALUATING, (state, now, elapsed) -> settlePhase(state, now, elapsed,
                new PhaseSettle(minEvalSeconds, COLD_START_GRACE_SECONDS, true, true,
                        () -> transitionToReview(state))));
        // REVIEW: roster-gated settle. fastPath=false so it does NOT settle on the
        // tooler agrees carried over from EVAL (that dropped the analyst mid-reasoning,
        // the exact bug); it waits for its own roster. Advances to SYNTHESIZING.
        table.put(Phase.REVIEW, (state, now, elapsed) -> settlePhase(state, now, elapsed,
                new PhaseSettle(minReviewSeconds, 0, false, false,
                        () -> finishReviewPass(state))));
        // RATIFY: roster-gated; closes or revises the moment every ratifier has answered.
        table.put(Phase.RATIFY, (state, now, elapsed) -> settleRatify(state));
        return table;
    }

    /** A phase's automatic-advance rule, invoked by the periodic phase checker. */
    @FunctionalInterface
    interface PhaseRule {
        void advance(ThreadState state, Instant now, long elapsed);
    }

    /** The phases that have an automatic transition edge (visible for testing). */
    Set<Phase> autoTransitionPhases() {
        return Collections.unmodifiableSet(autoTransitions.keySet());
    }

    // Eval cold-start grace: 0-signal threads may have agents scaling from zero
    // (KEDA ~60s pod startup + ~60s model load/triage). Wait this long before
    // declaring "no responses". Eval-only; REVIEW agents are already warm.
    private static final int COLD_START_GRACE_SECONDS = 120;

    /**
     * Settle-and-advance for a roster-gated discussion phase. ONE implementation
     * shared by EVALUATING and REVIEW, parameterized by {@link PhaseSettle}.
     * Previously these were two functions that drifted apart - eval was
     * roster-gated, review was a blunt timer - which is exactly how a slow analyst's
     * REVIEW contribution got dropped (the coordinator synthesized before the
     * analyst finished). Sharing the logic makes that divergence impossible.
     *
     * State first: when the phase's roster (the selected toolers in EVALUATING, the
     * woken analysts in REVIEW) is known and every member has published a terminal
     * signal in this phase (agree / concern / stand_aside / block / failure, including
     * failure-by-deadline) with none pending, the phase advances at once, inside its
     * floor and without a quiet period ({@link #rosterSignalled}).
     *
     * Otherwise, past the floor, advance only when the phase's participants have
     * SETTLED: every agent that published triaging/evaluating has reached a terminal
     * signal, the table has been quiet for settleSeconds, OR (eval cold-start) nobody
     * has responded yet and we are still inside the grace. The EVALUATING
     * sufficient-consensus fast path is unchanged. No fixed wall-clock phase timeout -
     * per-agent P90 deadlines (checkEvaluationTimeouts) bound it.
     */
    void settlePhase(ThreadState state, Instant now, long elapsed, PhaseSettle cfg) {
        // Don't advance while the advisory LLM call is still running (eval only):
        // agents won't respond until advisory_ready is published.
        if (cfg.checkAdvisoryPending() && state.advisoryPending.get()) return;

        // Expire agents past their P90+grace deadline -> synthetic failure. The
        // ONLY per-agent timeout; heartbeats keep a deadline refreshed.
        checkEvaluationTimeouts(state);

        // A clarifying question holds the phase until its asker has signalled again, whoever
        // is pending at the moment and whether or not the asker is on the roster. A deadline
        // that passes ends the question (checkEvaluationTimeouts), so this never holds forever.
        if (heldOrAdvancedAfterReadings(state, cfg)) return;

        // State first: once every participant the phase waits for has published a
        // terminal signal in this phase, it advances without waiting out the floor or
        // a quiet period. The floor and quiet paths below are only the safety net
        // while the roster is unknown or a participant is still pending.
        if (rosterSignalled(state)) {
            log.info("Thread {} every participant of {} has signalled after {}s - transitioning",
                    state.threadId, state.phase, elapsed);
            settle(state, cfg, "roster_signalled");
            return;
        }

        if (elapsed < cfg.floorSeconds()) return;

        // Fast settle: enough substantive agrees + quiet, without waiting out a
        // slow straggler's deadline. See [[Coordinator Sufficient-Agrees Settle]].
        // Not in a second gathering: the earlier agrees would settle it before the agents asked again answer.
        if (secondBrief.fastPath(cfg.fastPath(), state) && hasSufficientConsensus(state, now)) {
            log.info("Thread {} sufficient consensus ({} agrees), settling - {} pending dropped",
                    state.threadId, toolerAgreeCount(state), state.pendingEvaluations.size());
            settle(state, cfg, "fast_path");
            return;
        }

        // Roster gate: never advance while a participant is still in-flight. This
        // is the fix for REVIEW - it now waits for the analyst the same way eval
        // waits for toolers, instead of synthesizing on a blunt minReviewSeconds timer.
        if (!canSettle(state)) return;

        advanceIfSettled(state, now, elapsed, cfg);
    }

    /**
     * True while something outside the roster holds the phase: a clarifying question, a reading round, or a call to another crew that
     * has no outcome (its answer is evidence the table has not weighed). The call's outcome, whether an answer, a
     * refusal or the callee being unavailable, ends the hold, and so does a person's stop, which closes the thread.
     */
    private static boolean holdsPhase(ThreadState state) {
        return state.holdsForTurns() || state.peerCalls.holding();
    }

    /**
     * True when there is nothing to settle now: something holds the phase, or it had settled and waited for
     * the readings, which are over, so it has just advanced.
     */
    private boolean heldOrAdvancedAfterReadings(ThreadState state, PhaseSettle cfg) {
        if (holdsPhase(state)) {
            return true;
        }
        var waited = state.readings.takeSettled(state.phase.name());
        waited.ifPresent(basis -> advance(state, cfg, basis));
        return waited.isPresent();
    }

    /** The phase has settled on {@code basis}: it advances, unless the thread's reading round starts first. */
    private void settle(ThreadState state, PhaseSettle cfg, String basis) {
        if (!reading.begin(state, basis)) {
            advance(state, cfg, basis);
        }
    }

    private void advance(ThreadState state, PhaseSettle cfg, String basis) {
        events.get().settled(state, basis);
        cfg.advance().run();
    }

    /** Advance once the roster has settled; otherwise hold inside the cold-start grace. */
    private void advanceIfSettled(ThreadState state, Instant now, long elapsed, PhaseSettle cfg) {
        if (hasSubstantiveSignal(state, toolerAgreeCount(state)) && isQuiet(state, now)) {
            log.info("Thread {} all participants settled after {}s - transitioning", state.threadId, elapsed);
            settle(state, cfg, "quiet");
            return;
        }
        if (!state.pendingEvaluations.isEmpty()) return;        // someone still pending
        if (isColdStartWaiting(state, elapsed, cfg)) return;    // 0 signals, agents scaling from zero
        log.info("Thread {} no pending participants after {}s - transitioning", state.threadId, elapsed);
        settle(state, cfg, "no_pending");
    }

    /**
     * The state-driven settle guard: never settle on state while a participant of
     * the phase (a selected tooler in EVALUATING, a woken analyst in REVIEW) has not
     * published agree, concern, block, stand_aside or failure in this phase, or is
     * still pending. An unknown roster never settles on state.
     */
    // Visible for testing
    static boolean rosterSignalled(ThreadState state) {
        var roster = state.phaseRoster.get();
        return roster != null && roster.allSignalled(state.pendingEvaluations);
    }

    /** Quiet = terminal-signal silence (heartbeats don't count) for settleSeconds. */
    private boolean isQuiet(ThreadState state, Instant now) {
        return state.lastSignalReceived != null
                && Duration.between(state.lastSignalReceived, now).getSeconds() >= settleSeconds;
    }

    /** Substantive = a non-researcher agree, a concern, or a block (researcher agrees don't count). */
    // Visible for testing
    static boolean hasSubstantiveSignal(ThreadState state, long toolerAgrees) {
        return toolerAgrees > 0 || !state.concernSignals.isEmpty() || !state.blockSignals.isEmpty();
    }

    /** Eval cold-start hold: grace enabled, zero signals, still inside the window. */
    // Visible for testing
    static boolean isColdStartWaiting(ThreadState state, long elapsed, PhaseSettle cfg) {
        return cfg.coldStartGraceSeconds() > 0 && hasZeroSignals(state)
                && elapsed < cfg.coldStartGraceSeconds();
    }

    /**
     * Per-phase settle configuration. {@code advance} is the next-phase transition
     * (transitionToReview for EVALUATING, transitionToSynthesis for REVIEW).
     */
    record PhaseSettle(int floorSeconds, int coldStartGraceSeconds,
                       boolean fastPath, boolean checkAdvisoryPending, Runnable advance) {}

    /**
     * Returns true when a thread has received zero terminal signals of any kind.
     */
    // Visible for testing
    static boolean hasZeroSignals(ThreadState state) {
        return hasNoVotes(state)
                && state.blockSignals.isEmpty()
                && state.failureSignals.isEmpty();
    }

    /** True when no agree, stand_aside, or concern signal has arrived. */
    private static boolean hasNoVotes(ThreadState state) {
        return state.agreeSignals.isEmpty()
                && state.standAsideSignals.isEmpty()
                && state.concernSignals.isEmpty();
    }

    /**
     * ADVISORY → EVALUATING: One coordinator reasoning call that selects the subcommittee
     * AND produces a framing brief, grounded in the crew capability catalog.
     *
     * Primary path: coordinator LLM call over crewResumesCache produces
     * {"selected": [...], "brief": "...", "technologies": [...]}.
     * The brief is posted as the advisory message (dashboard timeline);
     * the selected list becomes the innerCircle.
     *
     * Fallback chain (if reasoning fails or returns no usable selection):
     * 1. Vector similarity via ResumeSearchClient (same as the old primary path).
     * 2. runTriage LLM call (existing logic, uses advisory technologies).
     * 3. Broadcast to all (no innerCircle).
     *
     * Runs async to avoid blocking the phase transition checker.
     */
    private void transitionToEvaluating(ThreadState state) {
        // Once per thread: the phase stays ADVISORY until the task below claims the edge, and the checker ticks meanwhile.
        if (!state.advisoryDispatched.compareAndSet(false, true)) return;
        try {
            // The crew lookup (a lock and a KV read) runs on the llmExecutor, never on the phase checker.
            submitLlm(() -> leaveAdvisory(state));
        } catch (RuntimeException e) {
            state.advisoryDispatched.set(false); // nothing is queued: a later tick may dispatch again
            throw e;
        }
    }

    /**
     * The ADVISORY edge, on the llmExecutor. The thread's phase moves only if it is still ADVISORY with no
     * stop or close under way (one step under the thread's lock, which the stop and the close also take), so a
     * thread stopped, closed or paused since the dispatch is left as it is and never reopened. A paused
     * thread comes back to ADVISORY on resume, so the dispatch is released for the next tick.
     */
    private void leaveAdvisory(ThreadState state) {
        boolean alone = crewHasNoMembers(loadCrewResumes());
        if (!state.claimAdvisory(alone ? Phase.SYNTHESIZING : Phase.EVALUATING)) {
            state.advisoryDispatched.set(false);
            log.info("Thread {} left ADVISORY before its edge ran (phase {}); nothing started", state.threadId, state.phase);
            return;
        }
        if (alone) {
            runCoordinatorAlone(state);
            return;
        }
        enterEvaluating(state);
        runAdvisoryGeneration(state);
    }

    /** ADVISORY to EVALUATING: the crew has agents, so the coordinator selects and briefs them. */
    private void enterEvaluating(ThreadState state) {
        state.advisoryPending.set(true);
        enterPhase(state, PHASE_ADVISORY);
        log.info("Thread {} → EVALUATING phase (coordinator reasoning select+brief)", state.threadId);
    }

    /**
     * True when the operator published the crew's resumes and they name no agent besides the
     * coordinator: the coordinator is alone. An absent catalog (null: nothing published yet, or
     * unreadable) is unknown, never empty, so the normal path runs. Skills are not members.
     *
     * <p>The catalog it reads is {@link #loadCrewResumes()}'s cache: a failed or empty KV read returns the
     * last catalog, and a mounted resumes file is read once and never reloaded. So a coordinator can act on a
     * catalog one revision old: after an agent is added it may still read "alone" until the next KV read
     * succeeds, and it answers that one question directly, which is the answer a crew of one gives. The other
     * direction cannot lock a crew out: an empty record only ever comes from the operator, and the revision
     * is checked on every call, so the next discussion after a good read sees the added agent.
     */
    static boolean crewHasNoMembers(String rawResumes) {
        if (rawResumes == null || rawResumes.isBlank()) return false;
        try {
            var arr = mapper.readTree(rawResumes);
            if (!arr.isArray()) return false;
            for (var node : arr) {
                if (!isSkillNode(node) && !node.path(FIELD_NAME).asText("").isEmpty()) return false;
            }
            return true;
        } catch (Exception e) {
            return false;
        }
    }

    /**
     * The coordinator's own answer, for a crew whose only member is the coordinator: there is no one to
     * triage, evaluate or wait for, so the thread leaves ADVISORY for SYNTHESIZING at once and never
     * enters EVALUATING. The edge is the crew's state, never a clock. With answer-directly on, the existing
     * reasoning call over an empty crew answers (it selects no one and writes its answer); with it
     * off, or when that call fails or says nothing, the synthesis over the empty discussion writes the
     * answer. Neither path waits.
     */
    private void runCoordinatorAlone(ThreadState state) {
        log.info("Thread {} - the crew has no member besides the coordinator; answering directly", state.threadId);
        state.synthesisPromptTooLarge = false;
        state.advisoryModelUse.set(null);
        state.memberTasks.set(MemberTasks.NONE);
        ReasoningResult reasoning = answerDirectlyEnabled ? runReasoningSelectBrief(state, noOtherAgents()) : null;
        if (answerDirectlyIfChosen(state, reasoning)) {
            return;
        }
        // enterPhase records the phase in the trace and the event log, as the direct answer does
        transitionToSynthesis(state, "coordinator_alone");
    }

    /**
     * The one "answer from the reasoning, or fall back" decision, shared by the advisory step and the lone
     * coordinator: when the reasoning succeeded, selected no one and wrote an answer, and the crew's
     * answer-directly flag is on, that answer is published and the thread closes (true); otherwise nothing
     * changes (false) and the caller falls back.
     */
    private boolean answerDirectlyIfChosen(ThreadState state, ReasoningResult reasoning) {
        if (!shouldAnswerDirectly(reasoning, answerDirectlyEnabled)) {
            return false;
        }
        state.advisoryInputTokens = reasoning.inputTokens();
        state.advisoryOutputTokens = reasoning.outputTokens();
        state.advisoryPending.set(false);
        answerDirectly(state, reasoning);
        return true;
    }

    /** The catalog of a crew with no member besides the coordinator: a statement of state, not an instruction. */
    static String noOtherAgents() {
        return PromptFiles.section(SELECTION_FILE, "no-other-agents");
    }

    /**
     * The EVALUATING-phase advisory generation, run on the llmExecutor. Picks the
     * subcommittee + framing via one of three paths (reasoning select+brief,
     * answer-directly, or the legacy similarity/advisory fallback), then publishes
     * the advisory and resets the evaluation clock. Decomposed from a CC-46 method;
     * each path is its own helper.
     */
    private void runAdvisoryGeneration(ThreadState state) {
        state.advisoryModelUse.set(null);
        state.memberTasks.set(MemberTasks.NONE);
        try {
            // Pre-filter, then reason: the resume vector search ranks the crew by
            // similarity to the question and returns the top-K; the coordinator reasons
            // + briefs over that narrow candidate set rather than all 23 agents (recall
            // from the search, precision from the LLM). When the resume search is
            // unavailable or empty, the catalog widens to the full crew.
            List<String> candidates = preFilterCandidates(state);
            String catalog = buildAdvisoryCatalog(loadCrewResumes(), candidates);
            ReasoningResult reasoning = null;
            if (catalog != null && !catalog.isEmpty()) {
                reasoning = runReasoningSelectBrief(state, catalog);
            } else {
                log.info("Thread {} - no crew capability catalog available, skipping reasoning select+brief",
                        state.threadId);
            }

            AdvisoryOutcome outcome;
            if (reasoning != null && !reasoning.selected().isEmpty()) {
                outcome = applyReasoningSelection(state, reasoning);
            } else if (answerDirectlyIfChosen(state, reasoning)) {
                // Reasoning SUCCEEDED but deliberately selected NO toolers: the coordinator
                // can answer this itself (general knowledge) and wrote that answer.
                // Distinct from a reasoning FAILURE (null), which falls back below. Gated by
                // kubemoot.discuss.answer-directly: a single-specialist crew (the fitness
                // judge) disables it so the coordinator always delegates to its specialist
                // instead of answering a coordinator-answerable-looking embedded question.
                // See [[Coordinator Empty Selection Treated As Failure]].
                return;
            } else {
                outcome = selectViaFallback(state);
            }

            state.advisoryContent = outcome.wisdom();
            state.advisoryTechnologies = new CopyOnWriteArrayList<>(outcome.technologies());
            state.primaryChannel = classifyChannelFromAdvisory(outcome.technologies());
            boolean logged = events.get().subcommitteeConvened(state, reasoning, outcome);

            metrics.advisoryCompleted(Duration.ofMillis(outcome.inferenceMs()));
            log.info("Thread {} advisory done in {}ms: technologies={}, layers={}, channel={}",
                    state.threadId, outcome.inferenceMs(), outcome.technologies(), outcome.layers(),
                    state.primaryChannel);

            if (!logged) return;
            announceSubcommittee(state, outcome.technologies(), outcome.layers(), outcome.wisdom(),
                    outcome.inferenceMs());
            log.info("Thread {} evaluation clock reset after advisory_ready ({}ms advisory)",
                    state.threadId, outcome.inferenceMs());

        } catch (Exception e) {
            log.warn("Advisory generation failed for thread {}: {}", state.threadId, LogContent.reason(e));
            // Still publish advisory_ready without advisory content, and reset the clock so
            // toolers get a full evaluation window.
            if (events.get().advisoryFailed(state)) {
                releaseToolers(state, List.of(), "Advisory generation failed");
            }
        }
    }

    /**
     * Tells the crew who was convened and starts the evaluation: the advisory, the
     * subcommittee line, then advisory_ready. The subcommittee is already in the log. A
     * restarted coordinator calls this to carry out a convening whose messages did not all
     * get out; the messages have ids made from the logged decision, so a repeat is dropped.
     */
    void announceSubcommittee(ThreadState state, List<String> technologies, List<String> layers, String wisdom,
                              long inferenceMs) {
        publishAdvisory(state.threadId, technologies, layers, wisdom, inferenceMs, state.advisoryModelUse.get());
        publishSubcommittee(state);
        // advisory_ready triggers tooler evaluation (includes innerCircle)
        releaseToolers(state, technologies, wisdom);
    }

    /**
     * Starts the evaluation and tells the toolers: the clock and roster reset, the roster
     * is written to the log, and only then is advisory_ready published.
     */
    private void releaseToolers(ThreadState state, List<String> technologies, String wisdom) {
        if (!events.get().enabled()) {
            // Log off: the order discussions have always had, advisory_ready first.
            publishAdvisoryReady(state, technologies, wisdom);
            resetEvaluationClock(state);
            return;
        }
        if (resetEvaluationClock(state)) {
            publishAdvisoryReady(state, technologies, wisdom);
        }
    }

    /**
     * Publish the one-line subcommittee message naming the agents the coordinator convened
     * and a short reason each. Sent only when a selection exists; a failure to publish never
     * blocks the discussion.
     * Visible for testing.
     */
    void publishSubcommittee(ThreadState state) {
        try {
            var circle = state.innerCircle;
            var conn = natsProvider.getConnection();
            if (conn == null || circle == null || circle.isEmpty()) return;
            spans.convened(state.threadId, circle);
            var members = SubcommitteeLine.members(mapper, new java.util.TreeSet<>(circle), loadCrewResumes());
            String derivedId = events.get().messageId(state, CoordinatorEvent.SUBCOMMITTEE_CONVENED, SubcommitteeLine.MESSAGE_TYPE);
            var message = Map.of(
                    FIELD_MESSAGE_ID, DerivedIds.idOrRandom(derivedId),
                    FIELD_THREAD_ID, state.threadId,
                    FIELD_AGENT_NAME, properties.agentName(),
                    FIELD_MESSAGE_TYPE, SubcommitteeLine.MESSAGE_TYPE,
                    FIELD_CONTENT, SubcommitteeLine.content(members),
                    FIELD_CHANNEL, CHANNEL_BROADCAST,
                    FIELD_TIMESTAMP, Instant.now().toString(),
                    FIELD_METADATA, SubcommitteeLine.metadata(members)
            );
            DerivedIds.publish(conn, broadcastSubject(state.crew, state.threadId), mapper.writeValueAsBytes(message),
                    derivedId);
        } catch (Exception e) {
            log.warn("Failed to publish subcommittee for thread {}: {}", state.threadId, LogContent.reason(e));
        }
    }

    /** Primary path: apply the reasoning call's selection as the inner circle. */
    private AdvisoryOutcome applyReasoningSelection(ThreadState state, ReasoningResult reasoning) {
        state.advisoryInputTokens = reasoning.inputTokens();
        state.advisoryOutputTokens = reasoning.outputTokens();
        state.innerCircle = ConcurrentHashMap.newKeySet();
        state.innerCircle.addAll(reasoning.selected());
        state.triageConfidence = 0.9; // Reasoning path is high confidence
        log.info("Thread {} - reasoning selected {} agents in {}ms: {}",
                state.threadId, reasoning.selected().size(), reasoning.inferenceMs(), reasoning.selected());
        state.memberTasks.set(reasoning.memberTasks());
        return new AdvisoryOutcome(reasoning.technologies(), List.of(), reasoning.memberTasks().combined(),
                reasoning.inferenceMs());
    }

    /**
     * Fallback path when reasoning failed/empty: a vector-similarity pre-filter plus
     * the classic advisory JSON call. Similarity-selected agents become the inner
     * circle; otherwise runTriage selects over the advisory technologies.
     */
    private AdvisoryOutcome selectViaFallback(ThreadState state) {
        log.info("Thread {} - reasoning select+brief failed or empty, trying similarity fallback",
                state.threadId);
        List<String> similaritySelected = preFilterCandidates(state);

        String advisoryPrompt = buildLegacyAdvisoryPrompt(state.userQuery, state);
        String systemPrompt = systemPromptFor(state);
        var inferenceStart = Stopwatch.start();
        var advisoryResult = chatService.hasDistinctTriageModel()
                ? chatService.triageChatWithTokens(systemPrompt, advisoryPrompt)
                : chatService.simpleLlmCallWithTokens(systemPrompt, advisoryPrompt);
        long inferenceMs = inferenceStart.elapsedMs();
        state.advisoryModelUse.set(advisoryResult.modelUse());
        recordPlacedCall(state, PHASE_ADVISORY, advisoryResult);
        state.advisoryInputTokens = advisoryResult.inputTokens();
        state.advisoryOutputTokens = advisoryResult.outputTokens();

        LegacyAdvisory parsed = parseLegacyAdvisory(advisoryResult.text());

        if (similaritySelected != null && !similaritySelected.isEmpty()) {
            // Similarity pre-filter returned agents (already logged by the pre-filter) -
            // use them as the inner circle and skip runTriage (avoids a second LLM call).
            state.innerCircle = ConcurrentHashMap.newKeySet();
            state.innerCircle.addAll(similaritySelected);
        } else {
            runTriage(state, parsed.technologies(), parsed.wisdom());
        }
        return new AdvisoryOutcome(parsed.technologies(), parsed.layers(), parsed.wisdom(), inferenceMs);
    }

    /**
     * Reset the evaluation clock and clear signals when the advisory step ends. With the
     * coordinator log on this is just before advisory_ready is published, so the roster
     * is in the log first; with it off, just after, as it always was. Signals received during advisory generation
     * (from agents reacting to the thread_start broadcast) are stale - they predate the
     * advisory. Resetting makes the settle window and timeouts measure from when toolers
     * receive advisory_ready, not from when the advisory LLM call started. Returns false
     * when the roster could not be written to the coordinator log, in which case
     * advisory_ready is not published.
     */
    // Visible for testing
    boolean resetEvaluationClock(ThreadState state) {
        state.phaseStarted = Instant.now();
        state.lastSignalReceived = null;
        state.agreeSignals.clear();
        state.concernSignals.clear();
        state.standAsideSignals.clear();
        state.blockSignals.clear();
        state.failureSignals.clear();
        state.failureTypes.clear();
        state.failureErrors.clear();
        state.failureCause = null;
        state.failedSources.clear();
        state.clearCapacitySignals();
        state.researcherAgents.clear();
        state.pendingEvaluations.clear();
        state.recheck.reset();
        state.declaredSignals.clear();
        state.phaseRoster.set(PhaseRoster.of(evaluationRoster(state.innerCircle, analystNamesFromResumes())));
        state.advisoryPending.set(false);
        return events.get().evaluationStarted(state);
    }

    /**
     * The agents EVALUATING waits for: the selected agents minus the analysts,
     * which act only in review. Empty (unknown) when no inner circle was selected.
     */
    // Visible for testing
    static Set<String> evaluationRoster(Set<String> innerCircle, Set<String> analysts) {
        if (innerCircle == null || innerCircle.isEmpty()) return Set.of();
        var roster = new HashSet<>(innerCircle);
        if (analysts != null) roster.removeAll(analysts);
        return Set.copyOf(roster);
    }

    /** The advisory inputs the EVALUATING tail needs, regardless of which path produced them. */
    record AdvisoryOutcome(List<String> technologies, List<String> layers, String wisdom, long inferenceMs) {}

    /** Parsed legacy advisory JSON: technologies, layers, and the wisdom/brief text. */
    record LegacyAdvisory(List<String> technologies, List<String> layers, String wisdom) {}

    /**
     * Parse the legacy advisory response into technologies / layers / wisdom. Tolerant
     * of a ```json code fence and of non-JSON: invalid JSON falls back to the raw text
     * as wisdom with empty technologies/layers. Pure (uses the static mapper) so it is
     * unit-tested directly.
     */
    static LegacyAdvisory parseLegacyAdvisory(String advisoryResponse) {
        List<String> technologies = new ArrayList<>();
        List<String> layers = new ArrayList<>();
        String wisdom = advisoryResponse != null ? advisoryResponse : "";
        if (advisoryResponse == null || advisoryResponse.isEmpty()) {
            return new LegacyAdvisory(technologies, layers, wisdom);
        }
        try {
            var jsonNode = mapper.readTree(JsonReply.body(advisoryResponse));
            if (jsonNode.has(FIELD_TECHNOLOGIES)) {
                jsonNode.get(FIELD_TECHNOLOGIES).forEach(n -> technologies.add(n.asText()));
            }
            if (jsonNode.has(FIELD_LAYERS)) {
                jsonNode.get(FIELD_LAYERS).forEach(n -> layers.add(n.asText()));
            }
            if (jsonNode.has(FIELD_WISDOM)) {
                wisdom = jsonNode.get(FIELD_WISDOM).asText();
            }
        } catch (Exception e) {
            log.debug("Fallback advisory response not valid JSON, using raw text: {}", LogContent.reason(e));
        }
        return new LegacyAdvisory(technologies, layers, wisdom);
    }

    /** Strip a leading/trailing ``` or ```json code fence and trim. Null-safe. */
    static String stripCodeFence(String raw) {
        if (raw == null) return "";
        String cleaned = raw.trim();
        if (cleaned.startsWith("```")) {
            cleaned = cleaned.replaceAll("^```\\w*\\n?", "").replaceAll("\\n?```$", "").trim();
        }
        return cleaned;
    }

    /**
     * Result of the coordinator's combined select+brief reasoning call.
     * All fields are parsed via mapper.readTree() - never via record/readValue (GraalVM native).
     */
    record ReasoningResult(
            List<String> selected,
            String brief,
            List<String> technologies,
            long inferenceMs,
            long inputTokens,
            long outputTokens,
            MemberTasks memberTasks,
            String answer
    ) {
        ReasoningResult(List<String> selected, String brief, List<String> technologies, long inferenceMs,
                        long inputTokens, long outputTokens, MemberTasks memberTasks) {
            this(selected, brief, technologies, inferenceMs, inputTokens, outputTokens, memberTasks, "");
        }

        /** A selection with a brief and no answer to the person. */
        ReasoningResult(List<String> selected, String brief, List<String> technologies, long inferenceMs,
                        long inputTokens, long outputTokens) {
            this(selected, brief, technologies, inferenceMs, inputTokens, outputTokens, MemberTasks.NONE, "");
        }
    }

    /**
     * True when the coordinator's reasoning SUCCEEDED but deliberately selected no
     * toolers AND wrote an answer in its {@code answer} member - the "answer directly"
     * decision (general knowledge / coordinator-answerable). The brief frames the question
     * for the crew and is never the answer. Distinct from a reasoning
     * FAILURE (null) or an empty/unusable result (a brief alone included), both of which fall
     * back to broadcast. See [[Coordinator Empty Selection Treated As Failure]].
     */
    static boolean shouldAnswerDirectly(ReasoningResult reasoning) {
        return reasoning != null && reasoning.selected().isEmpty() && !reasoning.answer().isBlank();
    }

    /**
     * Answer-directly gated by the crew's feature flag. When {@code enabled} is false
     * (single-specialist crews like the fitness judge), the coordinator NEVER answers
     * directly - it always falls through to selection so it delegates to its specialist.
     */
    static boolean shouldAnswerDirectly(ReasoningResult reasoning, boolean enabled) {
        return enabled && shouldAnswerDirectly(reasoning);
    }

    /**
     * Run the primary coordinator reasoning call: ONE LLM call that selects the
     * subcommittee AND produces a framing brief grounded in the crew capability catalog.
     *
     * Output contract: {"selected": ["agent-a","agent-b",...], "brief": "...", "technologies": [...]},
     * with "answer": "..." when nobody is selected.
     * Parsed with readTree() only - never records or readValue (GraalVM native fails silently on those).
     *
     * @return ReasoningResult on success, or null if the call failed or produced unusable output
     */
    ReasoningResult runReasoningSelectBrief(ThreadState state, String resumes) {
        try {
            String prompt = buildReasoningSelectPrompt(state.userQuery, resumes, state);
            String systemPrompt = systemPromptFor(state);
            var inferenceStart = Stopwatch.start();
            // This is a reasoning call (not a fast classification) - use the main model,
            // not the triage model, so the coordinator has full reasoning capacity.
            var result = chatService.simpleLlmCallWithTokens(systemPrompt, prompt);
            long inferenceMs = inferenceStart.elapsedMs();
            state.advisoryModelUse.set(result.modelUse());
            recordPlacedCall(state, PHASE_ADVISORY, result);

            String response = result.text();
            if (response == null || response.isEmpty()) {
                log.warn("Thread {} - reasoning select+brief returned empty response", state.threadId);
                return null;
            }

            // Parse with readTree() - never readValue/records (GraalVM native rule)
            var jsonNode = mapper.readTree(JsonReply.body(response));

            // Parse "selected" - list of agent names
            var selected = nonBlankTexts(jsonNode, FIELD_SELECTED);

            // Validate selected names against known agents (drop hallucinated names)
            var validSelected = validateAgentNamesList(selected);
            if (validSelected.size() < selected.size()) {
                log.warn("Thread {} - reasoning dropped {} hallucinated agent names (kept {})",
                        state.threadId, selected.size() - validSelected.size(), validSelected.size());
            }

            // Parse "brief" - the framing words of wisdom
            // A selection that names someone, but no agent of the crew, is a failed delegation, not the choice to
            // answer: its brief was written for that agent, so it is dropped and the caller falls back.
            boolean delegatedToNoOne = validSelected.isEmpty() && namesSomeone(jsonNode.path(FIELD_SELECTED));
            String brief = delegatedToNoOne || !jsonNode.has(FIELD_BRIEF) ? "" : jsonNode.get(FIELD_BRIEF).asText("");
            String answer = delegatedToNoOne ? "" : jsonNode.path(FIELD_ANSWER).asText("");

            // Parse "technologies" - optional, for channel classification
            var technologies = texts(jsonNode, FIELD_TECHNOLOGIES);

            // Parse "skills" - optional array of skill names selected by the coordinator
            recordSelectedSkills(state, parseAndValidateSkills(jsonNode));

            log.info("Thread {} - reasoning select+brief parsed: selected={}, technologies={}, brief {}, answer {}",
                    state.threadId, validSelected, technologies, LogContent.size(brief), LogContent.size(answer));
            LogContent.debug(log, "Thread {} brief: {}", state.threadId, truncate(brief, LOG_PREVIEW_CHARS));

            var memberTasks = MemberTasks.parse(jsonNode, validSelected, brief);
            if (!memberTasks.ignored().isEmpty()) {
                log.warn("Thread {} - dropped tasks for non-members {}", state.threadId, memberTasks.ignored());
            }
            return new ReasoningResult(validSelected, brief, technologies, inferenceMs,
                    result.inputTokens(), result.outputTokens(), memberTasks, answer);

        } catch (Exception e) {
            log.warn("Thread {} - reasoning select+brief call failed: {}", state.threadId, LogContent.reason(e));
            return null;
        }
    }

    /** True unless the selection is absent, null or an empty list: a lone name or an object names someone too. */
    static boolean namesSomeone(JsonNode selection) {
        return selection.isValueNode() ? !selection.isNull() && !selection.asText().isBlank() : !selection.isEmpty();
    }

    /** Records the coordinator's skill selection on the thread; an empty selection changes nothing. */
    // Visible for testing
    void recordSelectedSkills(ThreadState state, List<String> selectedSkills) {
        if (selectedSkills.isEmpty()) {
            return;
        }
        state.selectedSkills = ConcurrentHashMap.newKeySet();
        state.selectedSkills.addAll(selectedSkills);
        log.info("Thread {} - coordinator selected {} skills: {}",
                state.threadId, selectedSkills.size(), selectedSkills);
    }

    /** The text of each element of the array field, or an empty list when the field is not an array. */
    static List<String> texts(JsonNode node, String field) {
        var out = new ArrayList<String>();
        if (node.has(field) && node.get(field).isArray()) {
            node.get(field).forEach(n -> out.add(n.asText()));
        }
        return out;
    }

    /** Like {@link #texts}, with each element trimmed and blank elements dropped. */
    static List<String> nonBlankTexts(JsonNode node, String field) {
        var out = new ArrayList<String>();
        if (node.has(field) && node.get(field).isArray()) {
            node.get(field).forEach(n -> {
                String text = n.asText("").trim();
                if (!text.isEmpty()) out.add(text);
            });
        }
        return out;
    }

    /**
     * RAG pre-filter: rank the crew by resume-vector similarity to the question and
     * return the top-K candidate agent names. Used by BOTH the primary path (to narrow
     * the catalog the coordinator reasons over) and the fallback path (where the
     * similarity result is applied directly as the inner circle). Returns null when the
     * resume search is unavailable or finds nothing, so the caller widens to the full
     * catalog. Does NOT mutate state.innerCircle.
     */
    private List<String> preFilterCandidates(ThreadState state) {
        if (resumeSearchClient == null || !resumeSearchClient.isAvailable()) {
            log.debug("Thread {} - resume search not available for pre-filter", state.threadId);
            return null;
        }
        try {
            int topK = properties.discuss().resumePreFilterTopK();
            var agents = resumeSearchClient.searchResumes(state.userQuery, topK);
            if (agents != null && !agents.isEmpty()) {
                var candidates = CrewAnalysts.convenable(withAlwaysCandidates(agents), idleAnalysts(loadCrewResumes()));
                log.info("Thread {} - resume pre-filter ranked {} candidate agents: {}",
                        state.threadId, candidates.size(), candidates);
                return candidates.isEmpty() ? null : candidates;
            }
            log.info("Thread {} - resume pre-filter returned no matches", state.threadId);
        } catch (Exception e) {
            log.warn("Thread {} - resume pre-filter failed: {}", state.threadId, LogContent.reason(e));
        }
        return null;
    }

    /**
     * Union the cross-cutting always-candidate agents (config) into the domain-ranked
     * candidate list so a domain-agnostic capability (compute: counting, sorting, math)
     * reaches reasoning-select even though it never wins the domain similarity ranking.
     * See B0 in [[Crew Evasion - Answer From Available Data]].
     */
    private List<String> withAlwaysCandidates(List<String> ranked) {
        return unionAlwaysCandidates(ranked, alwaysCandidateNames(), knownAgentNames.get());
    }

    /** Comma-separated always-candidate agent names from config, trimmed and non-empty. */
    private List<String> alwaysCandidateNames() {
        return properties.discuss().alwaysCandidateAgents()
                .map(DiscussionOrchestrator::splitCsv)
                .orElseGet(List::of);
    }

    /** Split a comma-separated string into trimmed, non-empty tokens. */
    static List<String> splitCsv(String csv) {
        var out = new ArrayList<String>();
        for (var tok : csv.split(",")) {
            var t = tok.trim();
            if (!t.isEmpty()) out.add(t);
        }
        return out;
    }

    /**
     * Append each always-candidate name to the ranked list when it is not already
     * present and is a known crew agent. Preserves the ranked order; extras follow.
     * knownNames may be null/empty (validation disabled), in which case extras are
     * added as-is.
     */
    static List<String> unionAlwaysCandidates(List<String> ranked, List<String> extras,
            List<String> knownNames) {
        if (extras == null || extras.isEmpty()) return ranked;
        var result = new ArrayList<String>(ranked == null ? List.of() : ranked);
        boolean validate = knownNames != null && !knownNames.isEmpty();
        for (var name : extras) {
            boolean admissible = !validate || knownNames.contains(name);
            if (admissible && !result.contains(name)) {
                result.add(name);
            }
        }
        return result;
    }

    /**
     * Validate a plain list of agent name strings against knownAgentNames.
     * Returns only names that appear in the known list. Preserves order.
     */
    private List<String> validateAgentNamesList(List<String> names) {
        var known = knownAgentNames.get();
        if (known.isEmpty()) {
            return names;
        }
        var validated = new ArrayList<String>();
        for (var name : CrewAnalysts.convenable(names, idleAnalysts(loadCrewResumes()))) {
            if (known.contains(name)) {
                validated.add(name);
            } else {
                log.warn("Reasoning selected unknown agent '{}' - dropping (hallucinated name)", name);
            }
        }
        return validated;
    }

    /**
     * Parse the optional "skills" array from the coordinator JSON and validate names
     * against knownSkillNames. Returns empty list when field is absent or empty.
     * Mirrors validateAgentNamesList for agent names.
     */
    private List<String> parseAndValidateSkills(JsonNode jsonNode) {
        var raw = new ArrayList<String>();
        if (jsonNode.has(FIELD_SKILLS) && jsonNode.get(FIELD_SKILLS).isArray()) {
            jsonNode.get(FIELD_SKILLS).forEach(n -> {
                String name = n.asText("").trim();
                if (!name.isEmpty()) raw.add(name);
            });
        }
        if (raw.isEmpty()) return raw;
        return validateSkillNamesList(raw);
    }

    /**
     * Validate a list of skill names against knownSkillNames.
     * Returns only names present in the known set. Preserves order.
     */
    private List<String> validateSkillNamesList(List<String> names) {
        var known = knownSkillNames.get();
        if (known.isEmpty()) {
            return names;
        }
        var validated = new ArrayList<String>();
        for (var name : names) {
            if (known.contains(name)) {
                validated.add(name);
            } else {
                log.warn("Coordinator selected unknown skill '{}' - dropping (hallucinated name)", name);
            }
        }
        return validated;
    }

    private void publishAdvisory(String threadId, List<String> technologies, List<String> layers,
                                  String wisdom, long inferenceMs, ModelUse ranOn) {
        try {
            var conn = natsProvider.getConnection();
            if (conn == null) return;

            var metadata = new HashMap<String, Object>();
            metadata.put(FIELD_TECHNOLOGIES, technologies);
            metadata.put(FIELD_LAYERS, layers);
            metadata.put(FIELD_WISDOM, wisdom);
            metadata.put(FIELD_INFERENCE_MS, inferenceMs);
            // Surface coordinator GPU + model so the dashboard timeline can
            // render the same colored badge it does for toolers.
            putRanOn(metadata, ranOn);
            putFirstToken(metadata, chatService.lastSimpleCall());
            putMemberTasks(metadata, threads.get(threadId));

            String derivedId = events.get().messageId(threads.get(threadId), CoordinatorEvent.SUBCOMMITTEE_CONVENED, MSG_ADVISORY);
            var advisory = Map.of(
                    FIELD_MESSAGE_ID, DerivedIds.idOrRandom(derivedId),
                    FIELD_THREAD_ID, threadId,
                    FIELD_AGENT_NAME, properties.agentName(),
                    FIELD_MESSAGE_TYPE, MSG_ADVISORY,
                    FIELD_CONTENT, truncate(wisdom, ADVISORY_CONTENT_CHARS),
                    FIELD_CHANNEL, CHANNEL_BROADCAST,
                    FIELD_TIMESTAMP, Instant.now().toString(),
                    FIELD_METADATA, metadata
            );

            String crew = threads.containsKey(threadId) ? threads.get(threadId).crew : null;
            String subject = broadcastSubject(crew, threadId);
            DerivedIds.publish(conn, subject, mapper.writeValueAsBytes(advisory), derivedId);
            log.info("Published advisory to {} for thread {}", subject, threadId);

        } catch (Exception e) {
            log.debug("Failed to publish advisory: {}", LogContent.reason(e));
        }
    }

    /** The members' own tasks, so each reads only its own in place of the advisory text. */
    // Visible for testing
    static void putMemberTasks(Map<String, Object> metadata, ThreadState state) {
        if (state != null && state.memberTasks.get().hasTasks()) {
            metadata.put(MemberTasks.FIELD, state.memberTasks.get().tasks());
            metadata.put(MemberTasks.SHARED_BRIEF, state.memberTasks.get().sharedBrief());
        }
    }

    void publishAdvisoryReady(ThreadState state, List<String> technologies, String wisdom) {
        try {
            var conn = natsProvider.getConnection();
            if (conn == null) return;

            var metadata = advisoryReadyMetadata(state, technologies, wisdom);
            // With a task per member the text names every member's task, so the message agents read carries none of it.
            String advisorySummary = advisorySummary(technologies, state.memberTasks.get().hasTasks() ? "" : wisdom);
            String derivedId = events.get().messageId(state, CoordinatorEvent.EVALUATION_STARTED, MSG_ADVISORY_READY);

            var message = Map.of(
                    FIELD_MESSAGE_ID, DerivedIds.idOrRandom(derivedId),
                    FIELD_THREAD_ID, state.threadId,
                    FIELD_AGENT_NAME, properties.agentName(),
                    FIELD_MESSAGE_TYPE, MSG_ADVISORY_READY,
                    FIELD_CONTENT, advisorySummary,
                    FIELD_CHANNEL, CHANNEL_BROADCAST,
                    FIELD_TIMESTAMP, Instant.now().toString(),
                    FIELD_METADATA, metadata
            );

            String subject = broadcastSubject(state.crew, state.threadId);
            DerivedIds.publish(conn, subject, mapper.writeValueAsBytes(message), derivedId);
            log.info("Published advisory_ready to {} for thread {}", subject, state.threadId);

        } catch (Exception e) {
            log.warn("Failed to publish advisory_ready: {}", LogContent.reason(e));
        }
    }

    /** The advisory_ready metadata: the thread's question, advisory, context, inner circle, and skills. */
    // Visible for testing
    Map<String, Object> advisoryReadyMetadata(ThreadState state, List<String> technologies, String wisdom) {
        var metadata = new HashMap<String, Object>();
        metadata.put(FIELD_USER_QUERY, state.userQuery);
        metadata.put(FIELD_PRIMARY_CHANNEL, state.primaryChannel);
        putRanOn(metadata, state.advisoryModelUse.get());
        if (!technologies.isEmpty()) {
            metadata.put(FIELD_TECHNOLOGIES, technologies);
        }
        if (wisdom != null && !wisdom.isEmpty()) {
            metadata.put(MSG_ADVISORY, wisdom);
        }
        putRequester(metadata, state.asker.get().requester());
        // Include conversation context so toolers can resolve follow-up references
        var conversationContext = buildConversationContext(state.conversationId);
        if (!conversationContext.isEmpty()) {
            metadata.put(FIELD_CONVERSATION_CONTEXT, conversationContext);
        }
        // Include triage inner circle so toolers can skip evaluation early
        if (state.innerCircle != null && !state.innerCircle.isEmpty()) {
            metadata.put(FIELD_INNER_CIRCLE, new ArrayList<>(state.innerCircle));
            metadata.put("triageConfidence", state.triageConfidence);
        }
        // Propagate selected skills so a later chunk can inject skill bodies.
        // Absent when no skills were selected (behavior unchanged from baseline).
        if (state.selectedSkills != null && !state.selectedSkills.isEmpty()) {
            metadata.put(FIELD_SELECTED_SKILLS, new ArrayList<>(state.selectedSkills));
        }
        return metadata;
    }

    /** The asker's date and zone, so a harness agent's turn carries the same context line. */
    private static void putRequester(Map<String, Object> metadata, Requester requester) {
        if (requester != null) {
            metadata.put(Requester.METADATA_KEY, requester.toBusMetadata());
        }
    }

    /** The advisory_ready content: the technologies, when any, and the start of the advisory. */
    static String advisorySummary(List<String> technologies, String wisdom) {
        return !technologies.isEmpty()
                ? "Technologies: " + String.join(", ", technologies) + ". " + truncate(wisdom, LOG_PREVIEW_CHARS)
                : truncate(wisdom, LOG_PREVIEW_CHARS);
    }

    /**
     * Whether to skip the REVIEW phase and go straight to synthesis. True only
     * when exactly one tooler agreed, there is no dissent (no concerns,
     * no blocks), AND the crew has no analyst-role agents. Analysts act in
     * REVIEW, so if any exist the phase must run for them to self-select even
     * on a single caller agree.
     */
    static boolean shouldSkipReview(long toolerAgrees, int concerns, int blocks, boolean hasAnalysts) {
        return toolerAgrees == 1 && concerns == 0 && blocks == 0 && !hasAnalysts;
    }

    /**
     * The analysts review_ready wakes: the selected analysts, or every analyst when
     * none was selected (review_ready then carries no inner circle).
     */
    // Visible for testing
    static Collection<String> reviewersFor(List<String> analystCircle, Set<String> analysts) {
        if (analystCircle != null && !analystCircle.isEmpty()) return analystCircle;
        return analysts == null ? Set.of() : analysts;
    }

    /**
     * Start REVIEW's roster: every agent review_ready wakes is a participant and is
     * pending from the moment REVIEW begins, with the same deadline a triaging signal
     * opens, so REVIEW holds until each reviewer has signalled or expired. Eval-phase
     * stragglers are dropped so REVIEW waits only for its own participants.
     */
    // Visible for testing
    boolean seedReviewRoster(ThreadState state, Collection<String> reviewers, long nowMs) {
        state.pendingEvaluations.clear();
        state.phaseRoster.set(PhaseRoster.of(reviewers));
        long deadline = nowMs + properties.triageModel().timeoutSeconds() * 1000L;
        for (String reviewer : reviewers) {
            state.pendingEvaluations.put(reviewer, deadline);
        }
        boolean logged = events.get().reviewStarted(state);
        log.info("Thread {} review roster: {}", state.threadId, reviewers);
        return logged;
    }

    /**
     * EVALUATING → REVIEW (or direct to SYNTHESIS for single-agree).
     *
     * Single-agree: when exactly 1 tooler agrees with 0 concerns/blocks
     * and the crew has no analysts, skip review (no cross-checking needed) but
     * still run synthesis to clean up internal discussion formatting for end
     * users.
     */
    private void transitionToReview(ThreadState state) {
        metrics.evaluationCompleted(Duration.between(state.phaseStarted, Instant.now()));
        metrics.recordSignals(state.agreeSignals.size(), state.concernSignals.size(),
                state.standAsideSignals.size(), state.blockSignals.size());
        log.info("Thread {} evaluation complete ({} agrees, {} stand-asides, {} concerns, {} failures)",
                state.threadId, state.agreeSignals.size(), state.standAsideSignals.size(),
                state.concernSignals.size(), state.failureSignals.size());

        // Always run synthesis — tooler responses include internal discussion
        // formatting (tool call narration, agent role descriptions) that must be
        // cleaned up by the synthesis LLM before showing to end users.
        // Skip review phase for single-agree (no cross-checking needed) but still
        // synthesize for clean user-facing output.
        long toolerAgrees = state.agreeSignals.keySet().stream()
                .filter(name -> !state.researcherAgents.contains(name)).count();

        var analysts = analystNamesFromResumes();
        var plan = reviewPlan(state, analysts);
        state.reviewBasis = plan.basis();
        var skip = reasonToSkipReview(state, toolerAgrees, plan);
        if (skip.isPresent()) {
            if (REVIEW_OFF.equals(skip.get()) || NO_DISAGREEMENT.equals(skip.get())) {
                state.reviewSkipped = skip.get();
            }
            transitionToSynthesis(state, skip.get());
            return;
        }
        var analystCircle = plan.circle();
        log.info("Thread {} - review convened by {} ({}): {}", state.threadId, plan.basis(),
                reviewPolicy.convene(), analystCircle.isEmpty() ? "every analyst" : analystCircle);
        var passes = reviewPasses(reviewersFor(analystCircle, analysts), state.threadId);
        state.reviewSecondPass.set(passes.second());
        state.reviewFirstPass.set(List.of());
        startReviewPass(state, passes.first(), passes.second().isEmpty() ? analystCircle : passes.first());
    }

    /**
     * Why the thread goes from evaluation straight to synthesis, empty when a review is convened: every agent
     * failed the same way (nothing to review, and the review's deadlines would only delay the answer that names
     * the cause); one tooler agreed with no dissent in a crew with no analysts; or every finding agrees and no
     * analyst is relevant (nobody to fact-check the answer; the synthesis is told so, see buildSignalContext).
     */
    private Optional<String> reasonToSkipReview(ThreadState state, long toolerAgrees, ReviewConvening.Plan plan) {
        var unanimous = unanimousCause(state);
        if (unanimous.isPresent()) {
            log.info("Thread {} - every agent failed with {}, skipping review -> synthesis",
                    state.threadId, unanimous.get().id());
            return Optional.of("infrastructure_failure");
        }
        var byWhen = skipByReviewWhen(state);
        if (byWhen.isPresent()) {
            return byWhen;
        }
        if (shouldSkipReview(toolerAgrees, state.concernSignals.size(), state.blockSignals.size(), hasAnalysts)) {
            log.info("Thread {} - single tooler agree, skipping review -> synthesis", state.threadId);
            return Optional.of("skip_review");
        }
        if (nobodyRelevant(plan)) {
            log.info("Thread {} - no analyst is relevant and every finding agrees, skipping review -> synthesis",
                    state.threadId);
            return Optional.of("skip_review");
        }
        return Optional.empty();
    }

    /**
     * The archetype's reviewWhen decision: {@code review_off} when it is never, {@code no_disagreement} when it is
     * disagreement and the evaluation held no concern, block, failure or differing verdicts; empty otherwise.
     */
    private Optional<String> skipByReviewWhen(ThreadState state) {
        var when = reviewPolicy.when();
        boolean skip = when == ReviewConvening.When.NEVER
                || (when == ReviewConvening.When.DISAGREEMENT && !evaluationDisagrees(state));
        if (!skip) {
            return Optional.empty();
        }
        var reason = when == ReviewConvening.When.NEVER ? REVIEW_OFF : NO_DISAGREEMENT;
        log.info("Thread {} - review {} ({}), skipping review -> synthesis", state.threadId, reason, when);
        return Optional.of(reason);
    }

    /**
     * Whether the evaluation disagreed: any concern, block or failure, or at least two agents whose verdicts
     * are of different kinds (agree, or a declared kind by its own name; a stand-aside is not a verdict, and a lone
     * declared kind with no agree is one kind, not disagreement).
     */
    // Visible for testing
    static boolean evaluationDisagrees(ThreadState state) {
        if (!state.concernSignals.isEmpty() || !state.blockSignals.isEmpty() || !state.failureSignals.isEmpty()) {
            return true;
        }
        var kinds = new HashSet<String>();
        if (!state.agreeSignals.isEmpty()) {
            kinds.add(MSG_AGREE);
        }
        state.declaredSignals.values().forEach(d -> kinds.add(d.substring(0, Math.max(0, d.indexOf(':')))));
        return kinds.size() > 1;
    }

    /**
     * Begins a review pass: {@code reviewers} are the roster, the phase is entered, and review_ready wakes
     * {@code circle} (every analyst when empty). False, with a warning, when the roster's event could not
     * be logged and so nobody was woken.
     */
    private boolean startReviewPass(ThreadState state, Collection<String> reviewers, List<String> circle) {
        boolean logged = seedReviewRoster(state, reviewers, System.currentTimeMillis());
        enterReview(state);
        if (!logged) {
            log.warn("Thread {} - the review roster {} could not be logged; nobody was woken", state.threadId,
                    reviewers);
            return false;
        }
        publishReviewReady(state, circle);
        return true;
    }

    /**
     * A restarted coordinator in REVIEW: makes the passes again, and when the restored roster is the
     * first pass sets the second to follow; when it is the second pass, remembers the first so its
     * findings are shown again.
     */
    void restoreReviewPasses(ThreadState state) {
        var members = state.phaseRoster.get().members();
        var analysts = analystNamesFromResumes();
        var passes = reviewPasses(reviewersFor(reviewPlan(state, analysts).circle(), analysts), state.threadId);
        boolean ordered = reviewPolicy.order() == ReviewConvening.Order.GENERALISTS_FIRST;
        if (passes.second().isEmpty()) {
            if (ordered) warnSinglePass(state, members, passes, "the recomputed review has no second pass");
        } else if (members.equals(Set.copyOf(passes.first()))) {
            state.reviewSecondPass.set(passes.second());
        } else if (members.equals(Set.copyOf(passes.second()))) {
            state.reviewFirstPass.set(passes.first());
        } else {
            warnSinglePass(state, members, passes, "the restored roster matches neither recomputed pass");
        }
    }

    private void warnSinglePass(ThreadState state, Set<String> members, ReviewConvening.Passes passes, String why) {
        log.warn("Thread {} - review continues as one pass after the restart: {} (restored roster {}, recomputed passes {} then {})",
                state.threadId, why, new java.util.TreeSet<>(members), passes.first(), passes.second());
    }

    /** The passes the archetype's review order makes of the convened reviewers (see {@link ReviewConvening#passes}). */
    // Visible for testing
    ReviewConvening.Passes reviewPasses(Collection<String> reviewers) {
        return reviewPasses(reviewers, "");
    }

    private ReviewConvening.Passes reviewPasses(Collection<String> reviewers, String threadId) {
        try {
            String raw = loadCrewResumes();
            JsonNode resumes = raw == null || raw.isBlank() ? null : mapper.readTree(raw);
            return ReviewConvening.passes(reviewPolicy, reviewers, resumes);
        } catch (com.fasterxml.jackson.core.JsonProcessingException e) {
            log.warn("Thread {} - review order could not read the crew resumes ({}); reviewing together",
                    threadId, e.getMessage());
            return new ReviewConvening.Passes(List.copyOf(reviewers), List.of());
        }
    }

    /**
     * The review roster has signalled (an agree, a concern, a failure, or the deadline's failure, whichever
     * came, with no clarifying question open). With a second pass waiting, the domain analysts are woken
     * now and see what the first pass found; otherwise the thread goes to synthesis.
     */
    // Visible for testing
    void finishReviewPass(ThreadState state) {
        var next = state.reviewSecondPass.get();
        if (next.isEmpty()) {
            transitionToSynthesis(state);
            return;
        }
        state.reviewSecondPass.set(List.of());
        state.reviewFirstPass.set(List.copyOf(state.phaseRoster.get().members()));
        log.info("Thread {} - first review pass done, convening {}", state.threadId, next);
        startReviewPass(state, next, List.copyOf(next));
    }

    /** The thread moves to REVIEW: the roster is seeded, the phase begins. */
    void enterReview(ThreadState state) {
        state.phase = Phase.REVIEW;
        state.phaseStarted = Instant.now();
        enterPhase(state, "settled");
        metrics.setPendingEvaluations(state.pendingEvaluations.size());
    }

    /**
     * Wakes the analysts: review_ready with what the evaluation found. Its id is made from
     * the review roster's event, so a restarted coordinator that publishes it again is dropped
     * as a repeat.
     */
    void publishReviewReady(ThreadState state, List<String> analystCircle) {
        String content = reviewSummary(state, reviewWorking(state)) + reviewCatalog().forReview(state.threadId);
        publishReviewReady(state, analystCircle, content);
    }

    /** The helper that loads the list of the thread's stored files for the first review. */
    private ReviewCatalog reviewCatalog() {
        return reviewCatalog.updateAndGet(held -> held != null ? held : new ReviewCatalog(natsProvider, chatService));
    }

    private final AtomicReference<ReviewCatalog> reviewCatalog = new AtomicReference<>();

    /**
     * What the evaluation found, as the review shows it: each agree and concern, cut, with the {@code [CALL ...]}
     * lines of a cut finding kept. In the second pass the first pass's stand-asides, blocks and failures show too.
     */
    // Visible for testing
    static String reviewSummary(ThreadState state, ReviewWorking working) {
        var firstPass = state.reviewFirstPass.get().stream().sorted().toList();
        var extras = workingOfFindings(state, firstPass, working);
        var out = new StringBuilder();
        for (var agree : state.agreeSignals.entrySet()) {
            out.append("[").append(agree.getKey()).append("] ").append(shown(agree.getValue(), extras, MSG_AGREE, agree.getKey()))
                    .append("\n\n");
        }
        for (var concern : state.concernSignals.entrySet()) {
            out.append(ThreadLabels.of(MSG_CONCERN, concern.getKey())).append(' ')
                    .append(shown(concern.getValue(), extras, MSG_CONCERN, concern.getKey())).append("\n\n");
        }
        for (String name : firstPass) {
            if (state.standAsideSignals.contains(name)) out.append(ThreadLabels.of(MSG_STAND_ASIDE, name)).append("\n\n");
            appendFirstPassSignal(out, LABEL_BLOCK, name, state.blockSignals, extras);
            appendFirstPassSignal(out, LABEL_FAILURE, name, state.failureSignals, extras);
        }
        return out.toString();
    }

    /**
     * The working of the calls each finding names, read in the order a reviewer needs it most, so the
     * message's room goes to the objections first: concerns, then blocks and failures, then agrees.
     * Keyed by the kind and the agent.
     */
    private static Map<String, String> workingOfFindings(ThreadState state, List<String> firstPass,
                                                          ReviewWorking working) {
        var extras = new HashMap<String, String>();
        addWorking(extras, MSG_CONCERN, state.concernSignals, null, working);
        addWorking(extras, LABEL_BLOCK, state.blockSignals, firstPass, working);
        addWorking(extras, LABEL_FAILURE, state.failureSignals, firstPass, working);
        addWorking(extras, MSG_AGREE, state.agreeSignals, null, working);
        return extras;
    }

    private static void addWorking(Map<String, String> extras, String kind, Map<String, String> signals,
                                   List<String> only, ReviewWorking working) {
        for (var entry : signals.entrySet()) {
            if (only == null || only.contains(entry.getKey())) {
                extras.put(kind + "/" + entry.getKey(), working.forFinding(entry.getValue()));
            }
        }
    }

    private static void appendFirstPassSignal(StringBuilder out, String label, String name,
                                              Map<String, String> signals, Map<String, String> extras) {
        String content = signals.get(name);
        if (content != null) {
            out.append(ThreadLabels.authored(label, name)).append(' ')
                    .append(shown(content, extras, label, name)).append("\n\n");
        }
    }

    /** A finding as the review shows it: cut, with the working and output of the calls it names below it. */
    private static String shown(String finding, Map<String, String> extras, String kind, String agent) {
        return SecondBrief.cutEach(finding, DiscussionOrchestrator::cutKeepingCalls) + extras.getOrDefault(kind + "/" + agent, "");
    }

    /** What the review shows of the calls' working: read from the thread's stored files, nothing without a bus. */
    private ReviewWorking reviewWorking(ThreadState state) {
        var conn = natsProvider.getConnection();
        if (conn == null) {
            return ReviewWorking.none();
        }
        return ReviewWorking.of(conn, natsProvider.scope().workspaceBucket(),
                DiscussionArtifacts.threadPrefix(natsProvider.scope(), state.threadId));
    }

    private static final java.util.regex.Pattern CALL_LINE =
            java.util.regex.Pattern.compile("\\[(?:CALL|NO CALL) [^\\]]*+\\]");

    /** {@code text} cut to the review's snippet size, with its {@code [CALL ...]} lines kept after the cut. */
    // Visible for testing
    static String cutKeepingCalls(String text) {
        if (text == null || text.length() <= REVIEW_SNIPPET_CHARS) return text;
        var calls = new StringBuilder();
        var matcher = CALL_LINE.matcher(text);
        while (matcher.find()) calls.append('\n').append(matcher.group());
        if (calls.length() == 0) return truncate(text, REVIEW_SNIPPET_CHARS);
        return truncate(CALL_LINE.matcher(text).replaceAll("").strip(), REVIEW_SNIPPET_CHARS) + calls;
    }

    /**
     * Publishes review_ready with {@code content}, scoped to {@code analystCircle} when it is not empty.
     */
    private void publishReviewReady(ThreadState state, List<String> analystCircle, String content) {
        try {
            var conn = natsProvider.getConnection();
            if (conn == null) return;

            var metadata = new HashMap<String, Object>();
            metadata.put(FIELD_USER_QUERY, state.userQuery);
            metadata.put("agreeCount", state.agreeSignals.size());
            metadata.put("standAsideCount", state.standAsideSignals.size());
            metadata.put("concernCount", state.concernSignals.size());
            metadata.put("failureCount", state.failureSignals.size());
            AcceleratorLabels.put(metadata, AcceleratorLabels.fromEndpoint(ModelBinding.staticEndpoint(properties)));
            metadata.put(FIELD_MODEL_NAME, ModelBinding.modelName(properties.model().model()));

            // The inner circle scopes review_ready to the selected analysts (the
            // subscriber's isExcludedByInnerCircle gate); without one, every
            // analyst wakes. See [[Coordinator Domain-Scoped Analyst Subcommittee]].
            if (state.reviewBasis != null) {
                metadata.put(FIELD_REVIEW_BASIS, state.reviewBasis);
            }
            if (!analystCircle.isEmpty()) {
                metadata.put(FIELD_INNER_CIRCLE, analystCircle);
                log.info("Thread {} - scoping review to {} selected analyst(s): {}",
                        state.threadId, analystCircle.size(), analystCircle);
            }

            String derivedId = events.get().messageId(state, CoordinatorEvent.REVIEW_STARTED, MSG_REVIEW_READY);
            var message = Map.of(
                    FIELD_MESSAGE_ID, DerivedIds.idOrRandom(derivedId),
                    FIELD_THREAD_ID, state.threadId,
                    FIELD_AGENT_NAME, properties.agentName(),
                    FIELD_MESSAGE_TYPE, MSG_REVIEW_READY,
                    FIELD_CONTENT, content,
                    FIELD_CHANNEL, CHANNEL_BROADCAST,
                    FIELD_TIMESTAMP, Instant.now().toString(),
                    FIELD_METADATA, metadata
            );

            String subject = broadcastSubject(state.crew, state.threadId);
            DerivedIds.publish(conn, subject, mapper.writeValueAsBytes(message), derivedId);
            log.info("Published review_ready to {} for thread {}", subject, state.threadId);

        } catch (Exception e) {
            log.warn("Failed to publish review_ready: {}", LogContent.reason(e));
        }
    }

    /**
     * The coordinator's reasoning selected NO toolers because it can answer the
     * question itself; its brief IS the answer. Publish that brief as the synthesis
     * and close - no toolers are woken (they are not relevant), no eval/review wait,
     * and no second LLM call. Only invoked when reasoning SUCCEEDED with an empty
     * selection and a non-blank brief; a reasoning failure falls back instead.
     * See [[Coordinator Empty Selection Treated As Failure]].
     */
    // Visible for testing
    void answerDirectly(ThreadState state, ReasoningResult reasoning) {
        String channel = classifyChannelFromAdvisory(reasoning.technologies());
        state.primaryChannel = channel;
        state.advisoryContent = reasoning.answer();
        state.phase = Phase.SYNTHESIZING;
        boolean logged = events.get().answeredDirectly(state, reasoning);
        enterPhase(state, PHASE_DIRECT);
        metrics.advisoryCompleted(Duration.ofMillis(reasoning.inferenceMs()));
        log.info("Thread {} - coordinator selected no toolers; answering directly from reasoning ({}ms), no tooler wake",
                state.threadId, reasoning.inferenceMs());
        // Publish the advisory event so the dashboard thread timeline still shows the
        // coordinator's reasoning step - without it, a direct-answer thread looks like a
        // bare synthesis with no deliberation. The real latency lives on this advisory
        // metric/event (reasoning.inferenceMs); the synthesis below is a genuine ~0ms
        // no-op (no second LLM call), so its near-zero synthesisCompleted is expected,
        // not an anomaly.
        if (logged) {
            publishAdvisory(state.threadId, reasoning.technologies(), List.of(),
                    reasoning.answer(), reasoning.inferenceMs(), state.advisoryModelUse.get());
        }
        completeDirectAnswer(state, channel, reasoning.answer());
    }

    /**
     * Carries out a direct answer whose convening is in the log: the thread goes to
     * SYNTHESIZING if it has not, the advisory (the coordinator's reasoning) is published
     * again, and the logged answer is published. A restarted coordinator calls this; the messages
     * have ids made from the logged events, so a repeat is dropped.
     */
    void finishDirectAnswer(ThreadState state, String logged, List<String> technologies) {
        if (state.phase != Phase.SYNTHESIZING) {
            state.advisoryPending.set(false);
            state.phase = Phase.SYNTHESIZING;
            enterPhase(state, PHASE_DIRECT);
        }
        publishAdvisory(state.threadId, technologies, List.of(), logged, 0, state.advisoryModelUse.get());
        completeDirectAnswer(state, resolveChannel(state), logged);
    }

    /** The coordinator's answer, cleaned; one with nothing left is an empty synthesis. */
    private void completeDirectAnswer(ThreadState state, String channel, String written) {
        String answer = publishable(written, state);
        if (answer.isEmpty()) {
            handleEmptySynthesisResponse(state);
            return;
        }
        completeSynthesisPhase(state, channel, answer, Instant.now(), PHASE_DIRECT);
    }

    /**
     * REVIEW → SYNTHESIZED: LLM synthesizes final answer from all contributions.
     */
    private void transitionToSynthesis(ThreadState state) {
        transitionToSynthesis(state, "settled");
    }

    /** {@code reason} is why synthesis begins now: the phase settled, the review was skipped, or a stop was requested. */
    private void transitionToSynthesis(ThreadState state, String reason) {
        state.phase = Phase.SYNTHESIZING;
        state.synthesisPromptTooLarge = false;
        enterPhase(state, reason);
        Instant synthesisStart = Instant.now();
        log.info("Thread {} → SYNTHESIZING ({} agrees, {} concerns, {} stand-asides)",
                state.threadId, state.agreeSignals.size(), state.concernSignals.size(),
                state.standAsideSignals.size());
        beginSynthesis(state, synthesisStart);
    }

    /**
     * Writes the answer: the capacity message when no agent could get an accelerator, else
     * the synthesis call on the llmExecutor. A restarted coordinator calls this for a thread
     * that entered SYNTHESIZING and has no answer in its log yet.
     */
    void beginSynthesis(ThreadState state, Instant synthesisStart) {
        if (closeForCapacity(state, synthesisStart) || closeForInfrastructure(state, synthesisStart)) {
            return;
        }
        submitLlm(() -> runSynthesis(state, synthesisStart));
    }

    private void runSynthesis(ThreadState state, Instant synthesisStart) {
        try {
            String stored = storedResultsForSynthesis(state, synthesisStart);
            if (stored == null) {
                return;
            }
            events.get().synthesisStarted(state);
            // Count tooler agrees (excluding researchers like internet search)
            long synthToolerAgrees = state.agreeSignals.keySet().stream()
                    .filter(name -> !state.researcherAgents.contains(name)).count();

            // Always call LLM for synthesis: ADL rules in the panel archetype's
            // coordinator decision file guide the LLM to answer general knowledge directly or
            // report gaps for domain-specific questions.
            String signalContext = buildSignalContext(state, synthToolerAgrees, loadCrewResumes());
            // The synthesizer is tool-free and answers from the discussion only: the contributions with
            // the descriptions of the files they came from. A fact no agent stated is unknown.
            String threadText = ManifestText.strip(formatThread(state), false) + stored;
            String threadPrefix = signalContext + "\n\n" + SynthesisFiles.rulesFor(threadText);
            state.synthesisInput = threadPrefix + threadText;
            var offer = secondBrief.offer(state);
            var synthesisResult = synthesize(systemPromptFor(state), threadPrefix + threadText,
                    state.threadId, offer);
            // Cleaned here, once: the draft, the caller, memory and the bus all get this text.
            String response = publishable(synthesisResult.text(), state);
            // The call that asked for a second brief is part of what the synthesis cost.
            state.synthesisInputTokens = state.secondBrief.tokensIn() + synthesisResult.inputTokens();
            state.synthesisOutputTokens = state.secondBrief.tokensOut() + synthesisResult.outputTokens();
            // The second brief first: its claim refuses a stopped thread and says that the call was dropped.
            if (secondBrief.carryOut(state, offer, synthesisResult) || state.stopped) {
                return;
            }

            if (response.isEmpty()) {
                handleEmptySynthesisResponse(state);
                return;
            }

            // ADL-FIRST: Before adding behavioral logic here, consider whether it can
            // be expressed as an ADL rule in a PromptModule CR instead. Hardcoded Java
            // is a safety net for LLM non-compliance, the primary fix belongs in ADL.
            // See: the crew's coordinator PromptModule
            response = handleWaitResponse(state, response, synthToolerAgrees);
            if (response == null) return;

            String channel = resolveChannel(state);
            response = detectAndAppendGapHint(state, response, synthToolerAgrees, channel);

            // The synthesis is a draft: the contributors ratify it before it is released.
            if (!beginRatification(state, response, synthesisStart)) {
                completeSynthesisPhase(state, channel, response, synthesisStart, "synthesized");
            }

        } catch (Exception e) {
            log.warn("Synthesis failed for thread {}: {}", state.threadId, LogContent.reason(e));
            String fallback = fallbackAfterSynthesisFailure(state, e) + notReadNotice(state);
            closeThread(state, resolveChannel(state), fallback, answeredAs(state, OUTCOME_FALLBACK));
        }
    }

    /**
     * The model's text as it may be published: without the runtime's lines ({@link ManifestText#answer})
     * and the table-protocol lines it opens with ({@link ProtocolText#endOfLeadingProtocol}),
     * and empty when what is left is no answer, only table-protocol lines or tool-call markup
     * ({@link ProtocolText}).
     */
    private String publishable(String text, ThreadState state) {
        String cleaned = withoutLeadingProtocol(ManifestText.answer(text, state.speakers()), text, state);
        if (ProtocolText.isOnlyToolCallMarkup(cleaned)) {
            log.warn("Thread {} - the model text held only tool-call markup ({})", state.threadId,
                    LogContent.size(text));
            LogContent.debug(log, "Thread {} model text: {}", state.threadId, text);
        }
        return ProtocolText.isNoAnswer(cleaned) ? "" : cleaned;
    }

    /** {@code cleaned} without the table-protocol lines it opens with; {@code written} is the model's own text. */
    private String withoutLeadingProtocol(String cleaned, String written, ThreadState state) {
        var speakers = state.speakers().and(List.of(properties.agentName()));
        int end = ProtocolText.endOfLeadingProtocol(cleaned, speakers.agents());
        if (end == 0) {
            return cleaned;
        }
        log.warn("Thread {} - removed {} leading table-protocol lines from the model text", state.threadId,
                cleaned.substring(0, end).lines().filter(line -> !line.isBlank()).count());
        LogContent.debug(log, "Thread {} model text: {}", state.threadId, written);
        return cleaned.substring(end);
    }

    /** One synthesis call over the discussion; the draft is the answer. */
    ChatService.SimpleLlmResult synthesize(String systemPrompt, String conversation, String threadId) {
        var result = chatService.simpleLlmCallWithTokens(systemPrompt, conversation);
        recordPlacedCall(threads.get(threadId), PHASE_SYNTHESIS, result);
        return result;
    }

    /** The synthesis call, offering the second brief when there is one to offer; see {@link SecondBrief}. */
    private ChatService.SimpleLlmResult synthesize(String systemPrompt, String conversation, String threadId,
                                                   Optional<SecondBriefTool> offer) {
        if (offer.isEmpty()) {
            return synthesize(systemPrompt, conversation, threadId);
        }
        var result = chatService.simpleLlmCallOffering(systemPrompt, conversation, offer.get());
        recordPlacedCall(threads.get(threadId), PHASE_SYNTHESIS, result);
        return result;
    }

    /**
     * The synthesis gave no answer (nothing, only table-protocol lines or tool-call markup, see ProtocolText): the thread
     * closes as not answered, with what the agents found when they found anything. No second synthesis call.
     */
    private void handleEmptySynthesisResponse(ThreadState state) {
        log.warn("Thread {} - the synthesis holds no answer; closing as not answered", state.threadId);
        closeThread(state, resolveChannel(state), buildFallbackResponse(state) + notReadNotice(state),
                CoordinatorWire.NO_ANSWER);
    }

    /**
     * Safety net: the WAIT rule is defined in the panel archetype's coordinator synthesis file.
     * This Java guard catches LLM non-compliance — if the LLM returns WAIT
     * despite signals existing, override it rather than silently dropping the thread.
     *
     * @return the response, or null when a WAIT closed the thread: with no signals, or else as not answered
     */
    private String handleWaitResponse(ThreadState state, String response, long toolerAgrees) {
        if (!response.trim().startsWith("WAIT")) {
            return response;
        }
        boolean hasAnySignals = !state.standAsideSignals.isEmpty()
                || !state.agreeSignals.isEmpty()
                || !state.concernSignals.isEmpty()
                || !state.failureSignals.isEmpty();
        if (!hasAnySignals) {
            log.info("Thread {} synthesis returned WAIT — no signals yet", state.threadId);
            String ch = resolveChannel(state);
            publishThreadClose(state.threadId, ch);
            state.phase = Phase.CLOSED;
            closedThread(state, "no_signals", ch);
            events.get().checkAtClose(state);
            completePending(state.threadId, null);
            return null;
        }
        log.info("Thread {} — WAIT overridden, {} stand-asides present, running gap detection",
                state.threadId, state.standAsideSignals.size());
        String channel = resolveChannel(state);
        String answer = detectAndAppendGapHint(state, buildFallbackResponse(state), toolerAgrees, channel);
        closeThread(state, channel, answer + notReadNotice(state), CoordinatorWire.NO_ANSWER);
        return null;
    }

    private static final String ONBOARD_DOC_HINT =
            "You can optionally include a documentation URL: `onboard <domain> <docs-url>`"; // person-facing

    /**
     * Three-tier gap detection: tool-gap vs tooler-gap vs no gap.
     * Only TOOLER agrees count — researcher agrees don't prevent gap detection.
     * Appends onboarding hints to the response when a gap is detected and the crew has onboarding
     * enabled; without it the user is not offered a reply nothing would answer.
     */
    // Visible for testing
    String detectAndAppendGapHint(ThreadState state, String response,
                                           long toolerAgrees, String channel) {
        var gapType = classifyGap(state, toolerAgrees);

        if (gapType == GapType.TOOL_GAP) {
            metrics.toolGap();
            if (properties.onboarding().enabled()) {
                response += "\n\n---\n"
                          + "To expand coverage for this topic, reply: `onboard <tool-domain>`\n"
                          + ONBOARD_DOC_HINT;
            }
            publishGapDetected(state.threadId, channel, state.userQuery, state.concernSignals, gapType);
        } else if (gapType == GapType.TOOLER_GAP) {
            metrics.toolerGap();
            if (properties.onboarding().enabled()) {
                response += "\n\n---\nTo add a tooler for this domain, reply: `onboard <domain>`\n"
                          + ONBOARD_DOC_HINT;
            }
            publishGapDetected(state.threadId, channel, state.userQuery, Map.of(), gapType);
        } else if (gapType == GapType.GATHER_GAP) {
            // Every failed agent reached its tools (or its model) and could not get a usable
            // answer: a refused query, a missing resource, or turns spent. Nothing is broken,
            // so no operator guidance and no onboarding suggestion; the log names each cause.
            log.info("Thread {}: gather gap, toolers reached their tools but could not get an answer from them: {}",
                    state.threadId, failureTypesByAgent(state));
            publishGapDetected(state.threadId, channel, state.userQuery, Map.of(), gapType);
        } else if (gapType == GapType.INFRASTRUCTURE_GAP) {
            // Toolers tried to evaluate but their tools failed: an infrastructure problem
            // (tool server down, model out of memory, tool-loop iterations exhausted), not a
            // missing tooler, so no onboarding suggestion. The answer itself says only that
            // some sources could not be reached (failedSourcesNote below). What an operator
            // should check goes to the log and the gap-detected signal, never into the answer.
            log.warn("Thread {}: infrastructure gap, toolers {} could not complete their evaluation. {}",
                    state.threadId, new java.util.TreeSet<>(state.failureSignals.keySet()), OPERATOR_GUIDANCE);
            publishGapDetected(state.threadId, channel, state.userQuery, Map.of(), gapType);
        }

        return response + failedSourcesNote(state, loadCrewResumes());
    }


    /** The failed agents' declared descriptions in plain words; never tool names or keys. */
    private static String failedSourcePhrases(java.util.Collection<String> agents, String resumesJson) {
        String phrases = String.join("; ", FailedSourceWording.phrases(resumesJson, agents));
        return phrases.isEmpty() ? "" : " (affected: " + phrases + ")";
    }

    /** Each failed agent with the failureType it published (blank when none), sorted by agent. */
    private static Map<String, String> failureTypesByAgent(ThreadState state) {
        var out = new java.util.TreeMap<String, String>();
        state.failureSignals.keySet().forEach(agent -> out.put(agent, state.failureTypes.getOrDefault(agent, "")));
        return out;
    }

    private static FailureBlame.Split failureSplit(ThreadState state) {
        return FailureBlame.split(state.failureSignals, state.failureTypes, state.failureErrors);
    }

    /** The tool names a failure signal names in {@code metadata.failedTool} (comma-joined), safe to show a user. */
    // Visible for testing
    static java.util.List<String> failedSourceNames(JsonNode msg) {
        String joined = msg == null ? "" : msg.path(FIELD_METADATA).path("failedTool").asText("");
        return java.util.Arrays.stream(joined.split(","))
                .map(String::trim)
                .filter(name -> SOURCE_NAME.matcher(name).matches())
                .toList();
    }

    /**
     * The closing note for an answer written while agents reported failure, so the answer never
     * reads as complete when a source was missing. It speaks in user terms: what the failed
     * agents do, in their declared description (see {@link FailedSourceWording}), with no tool
     * names, agent names, addresses or error text (those stay in the failure signal, the logs
     * and the dashboard). Empty when no agent failed. The one place the wording lives.
     */
    // Visible for testing
    static String failedSourcesNote(ThreadState state, String resumesJson) {
        if (state.failureSignals.isEmpty()) {
            return "";
        }
        var split = failureSplit(state);
        var note = new StringBuilder("\n\n---\n");
        if (!split.infrastructure().isEmpty()) {
            note.append("Some sources could not be reached")
                    .append(failedSourcePhrases(split.infrastructure(), resumesJson)).append(". ");
        }
        if (!split.agent().isEmpty()) {
            note.append("Some sources were reached but gave no usable answer")
                    .append(failedSourcePhrases(split.agent(), resumesJson)).append(". ");
        }
        return note.append("This answer does not include what they would have provided.").toString();
    }

    // Visible for testing
    enum GapType {
        NONE, TOOL_GAP, TOOLER_GAP, INFRASTRUCTURE_GAP,
        /** Every failed agent reached its tools and could not get a usable answer: its own failure, nothing broken. */
        GATHER_GAP
    }

    // Visible for testing
    GapType classifyGap(ThreadState state, long toolerAgrees) {
        if (toolerAgrees == 0) {
            GapType noAgreeGap = classifyNoAgreeGap(state);
            if (noAgreeGap != GapType.NONE) {
                return noAgreeGap;
            }
        }

        return isToolerGapCandidate(state, toolerAgrees) ? GapType.TOOLER_GAP : GapType.NONE;
    }

    /**
     * The gap when no tooler agreed: TOOL_GAP when toolers raised tool-gap concerns,
     * INFRASTRUCTURE_GAP when toolers tried and any failure is a broken tool, backend or model
     * server (or has no evidence), GATHER_GAP when every failure is the agents' own (see
     * {@link FailureBlame}), else NONE.
     */
    // Visible for testing
    static GapType classifyNoAgreeGap(ThreadState state) {
        if (!state.concernSignals.isEmpty()) {
            return GapType.TOOL_GAP;
        }
        // Infrastructure gap: toolers tried to evaluate but their tools/MCP
        // calls failed (failure signal). Distinct from TOOLER_GAP (no
        // relevant expertise) because the fix is to stabilise the failing
        // infrastructure, NOT to onboard a new tooler. Takes precedence
        // over TOOLER_GAP when both apply: failures are a stronger
        // signal than stand-asides about what went wrong.
        if (!state.failureSignals.isEmpty()) {
            return failureSplit(state).infrastructure().isEmpty() ? GapType.GATHER_GAP : GapType.INFRASTRUCTURE_GAP;
        }
        return GapType.NONE;
    }

    /**
     * True when the signals point at missing expertise (no agree, no concern, at
     * least one stand_aside) or the triage confidence was low.
     */
    // Visible for testing
    boolean isToolerGapCandidate(ThreadState state, long toolerAgrees) {
        boolean fromSignals = toolerAgrees == 0 && state.concernSignals.isEmpty()
                && !state.standAsideSignals.isEmpty();
        if (!fromSignals && state.triageConfidence >= 0 && state.triageConfidence < 0.3) {
            log.info("Thread {} - triage confidence {}, flagging as tooler gap",
                    state.threadId, state.triageConfidence);
            return true;
        }
        return fromSignals;
    }

    /**
     * Publish synthesis, close the thread, record metrics, and complete the pending future.
     */
    private void completeSynthesisPhase(ThreadState state, String channel, String response,
                                         Instant synthesisStart, String outcome) {
        metrics.synthesisCompleted(Duration.between(synthesisStart, Instant.now()));
        log.info("Thread {} → CLOSED (synthesized)", state.threadId);
        closeThread(state, channel, response, outcome);
    }

    /**
     * The single terminal-close path. EVERY way a discussion ends - normal synthesis,
     * empty-response fallback, and the hard-ceiling watchdog - funnels through here so
     * the steps (publish the synthesis answer, close the thread, mark CLOSED, record
     * completion, complete the caller's future) cannot drift apart. Drift between two
     * copies of a close path is the analyst-drop class of bug the project warns about.
     * The caller records any phase-specific metric (e.g. synthesis duration) first.
     * Idempotent: completePending no-ops if the future is already completed.
     */
    void closeThread(ThreadState state, String channel, String response, String outcome) {
        if (state.stopped && !OUTCOME_STOPPED.equals(outcome)) {
            log.info("Thread {} was stopped; dropping the {} close", state.threadId, outcome);
            return;
        }
        boolean owner = beginClose(state);
        try {
            events.get().synthesisDone(state, outcome, channel, response);
            finishClose(state, channel, response, outcome);
        } finally {
            endClose(state, owner);
        }
    }

    /** Starts the close's outage wait unless a close of the thread already has one; true when this caller started it. */
    private boolean beginClose(ThreadState state) {
        return state.startCloseWait(outage::startWait);
    }

    private void endClose(ThreadState state, boolean owner) {
        if (owner) {
            state.closeWait.set(null);
        }
    }

    /**
     * The close after the answer is in the log: publish it, close the thread, record the
     * completion. A restarted coordinator calls this for a thread whose answer is logged
     * but whose close is not; the messages carry ids made from the logged events, so a
     * repeat of one that got out before the restart is dropped.
     */
    void finishClose(ThreadState state, String channel, String response, String outcome) {
        state.startCloseWait(outage::startWait);
        if (notOurs(state)) {
            // Another coordinator owns the thread: publish nothing, but do not keep the asker waiting.
            state.closeWait.set(null);
            completeFenced(state);
            return;
        }
        publishToThread(state.threadId, channel, response, MSG_SYNTHESIS, synthesisMetadata(state, outcome));
        publishThreadClose(state.threadId, channel, OUTCOME_STOPPED.equals(outcome));
        state.answer = response;
        state.phase = Phase.CLOSED;
        state.readings.dropOpen();
        closedThread(state, outcome, channel);
        events.get().checkAtClose(state);
        metrics.threadCompleted(Duration.between(state.threadCreated, Instant.now()));
        completePending(state.threadId, response);
        leases.get().release(state.threadId);
    }

    /**
     * Another coordinator owns the thread. With leases the call waiting for it follows the thread
     * to its end (see {@link #threadLost}); without them the asker is released with no answer.
     */
    private void completeFenced(ThreadState state) {
        if (leases.get().enabled()) {
            threadLost(state.threadId);
        } else {
            completePending(state.threadId, null);
        }
    }

    /**
     * True while the thread is open in memory, or being taken over: the leases keep renewing it.
     * A thread being rebuilt joins the map only when the rebuild is done, and its lease must
     * outlive that.
     */
    boolean threadIsOpen(String threadId) {
        ThreadState state = threads.get(threadId);
        return state != null ? state.phase != Phase.CLOSED : resume.get().isResuming(threadId);
    }

    /**
     * True when this replica must not act on the thread: another writer fenced it, or (with leases)
     * the lease on an open thread lapsed, so another replica may own it by now. Always false for a
     * closed thread with a lease released at close.
     */
    private boolean notOurs(ThreadState state) {
        return events.get().fenced(state) || (state.phase != Phase.CLOSED && !leases.get().holds(state.threadId));
    }

    /**
     * This replica no longer owns the thread (its lease lapsed or was taken, or its log shows
     * another writer): it stops acting on it, forgets it, and releases the call waiting for it,
     * which then follows the thread to the replica that owns it.
     */
    void threadLost(String threadId) {
        ThreadState state = threads.remove(threadId);
        if (state == null) {
            return;
        }
        state.trace.fence();
        spans.closed(threadId, "lost");
        leases.get().release(threadId);
        var future = pendingResults.remove(threadId);
        if (future != null) {
            future.completeExceptionally(new ThreadLostException(threadId));
        }
    }

    /**
     * The answer when the synthesis call failed: the fallback, naming a synthesis
     * prompt larger than every accelerator's context window when that was the cause.
     */
    String fallbackAfterSynthesisFailure(ThreadState state, Exception failure) {
        state.synthesisPromptTooLarge = isPromptTooLarge(failure);
        var exhausted = ai.kubemoot.agent.modelserver.BudgetExhaustedException.from(failure);
        if (exhausted != null) {
            // the Moot's own limit refused the coordinator's call: name it with its figures and the reset time,
            // whether or not agents contributed, never "no agent contributed"
            state.failureCause = FailureCause.BUDGET_EXHAUSTED;
            return exhausted.answer();
        }
        if (state.agreeSignals.isEmpty() && NoModelAvailableException.causes(failure)) {
            // the coordinator's own call found no model anywhere: name that, never "no agent contributed"
            state.failureCause = FailureCause.NO_MODEL_AVAILABLE;
            return FailureCause.NO_MODEL_AVAILABLE.answer();
        }
        return buildFallbackResponse(state);
    }

    /**
     * What the asker reads when no answer was written: what was asked and a way around, then what was
     * found, naming no agent; with nothing found, the named reason (capacity, size, infrastructure)
     * when the signals give one.
     */
    // Visible for testing
    String buildFallbackResponse(ThreadState state) {
        if (holdsFindings(state)) {
            var fb = new StringBuilder(state.synthesisPromptTooLarge ? SYNTHESIS_TOO_LARGE_PREFIX : "");
            fb.append(DiscussionFacts.noAnswerText(state.userQuery)).append(FOUND_LEAD);
            return fb.append(FallbackFindings.render(agreedFindings(state), storedSource(state), state.speakers())).toString();
        }
        return namedReason(state).orElseGet(() -> DiscussionFacts.noAnswerText(state.userQuery));
    }

    /** True when an agreeing agent wrote something or stored a result with something in it. */
    private boolean holdsFindings(ThreadState state) {
        return !state.agreeSignals.isEmpty() && FallbackFindings.holdsAny(agreedFindings(state), storedSource(state));
    }

    /**
     * The outcome of a close written in code: {@code outcome} when the text carries findings, else not
     * answered, as it is when it only names why nobody could answer.
     */
    private String answeredAs(ThreadState state, String outcome) {
        return state.failureCause == null && holdsFindings(state) ? outcome : CoordinatorWire.NO_ANSWER;
    }

    /** Why nobody answered when the signals name it: capacity, a prompt too large, or one infrastructure cause. */
    private Optional<String> namedReason(ThreadState state) {
        String capacity = capacityMessage(state);
        if (capacity != null) {
            return Optional.of(capacity);
        }
        if (state.synthesisPromptTooLarge) {
            return Optional.of(PROMPT_TOO_LARGE_MESSAGE);
        }
        var cause = noContributionCause(state);
        cause.ifPresent(named -> state.failureCause = named);
        return cause.map(FailureCause::answer);
    }

    /** The stored results of the thread to show beside the findings; none when they cannot be read. */
    StoredResults.Source storedSource(ThreadState state) {
        try {
            return new StoredResults(natsProvider, chatService).source(state.threadId);
        } catch (RuntimeException e) {
            log.warn("Could not read the stored results of thread {}: {}", state.threadId,
                    LogContent.reason(e));
            return StoredResults.Source.empty();
        }
    }

    /** Leads the toolers' raw findings when the synthesis prompt fit no accelerator's context window. */
    static final String SYNTHESIS_TOO_LARGE_PREFIX = "The findings below are too large together for the "
            + "context window any accelerator in this cluster gives the model that combines them, so they are shown "
            + "without a combined answer.\n\n";

    /** True when {@code e} is a refusal because the prompt fits no server's context window. */
    static boolean isPromptTooLarge(Throwable e) {
        return e instanceof ai.kubemoot.agent.modelserver.NoFitException nfe
                && REASON_PROMPT_TOO_LARGE.equals(nfe.reason());
    }

    static final String PROMPT_TOO_LARGE_MESSAGE = "The question and the evidence gathered for it are larger "
            + "than the context window any accelerator in this cluster gives the models, so it could not "
            + "be answered without losing part of it. Ask a narrower question, or give the model server a larger "
            + "per-request context window.";

    static final String ACCELERATOR_BUSY_MESSAGE = "This question could not be answered in time: every accelerator was busy "
            + "with other work. This is the cluster's capacity, not a fault in the question; ask again in a moment.";

    /**
     * The answer when no agent contributed because of accelerator capacity: at least one
     * agent stood aside with reason accelerator-busy, model-too-large or prompt-too-large, or was still
     * waiting for an accelerator when the discussion settled. Null when an agent
     * contributed (agree or concern) or no capacity reason was reported, so the
     * ordinary synthesis and fallback text apply.
     */
    // Visible for testing
    static String capacityMessage(ThreadState state) {
        if (!state.agreeSignals.isEmpty() || !state.concernSignals.isEmpty()) {
            return null;
        }
        var parts = new ArrayList<String>();
        if (state.capacityStandAsides.containsValue(REASON_MODEL_TOO_LARGE)) {
            parts.add(tooLargeMessage(state.tooLargeModels));
        }
        if (state.capacityStandAsides.containsValue(REASON_PROMPT_TOO_LARGE)) {
            parts.add(PROMPT_TOO_LARGE_MESSAGE);
        }
        if (state.capacityStandAsides.containsValue(REASON_ACCELERATOR_BUSY) || !state.waitingAgents.isEmpty()) {
            parts.add(ACCELERATOR_BUSY_MESSAGE);
        }
        return parts.isEmpty() ? null : String.join(" ", parts);
    }

    private static String tooLargeMessage(Set<String> models) {
        String named = models.isEmpty() ? "the model" : "the model " + String.join(", ", new java.util.TreeSet<>(models));
        return "No accelerator in this cluster can hold " + named + " this question needs; add a smaller Model or a larger accelerator.";
    }

    /**
     * The infrastructure cause most failed agents name, when no agent agreed, raised a concern
     * or blocked: the answer then says why nobody could answer. Empty when anyone contributed,
     * nobody failed, or no failure names a cause.
     */
    // Visible for testing
    static Optional<FailureCause> noContributionCause(ThreadState state) {
        if (!hasNoContribution(state)) {
            return Optional.empty();
        }
        return FailureCause.dominant(failureTypes(state));
    }

    /**
     * The infrastructure cause every agent that answered the thread names, when none
     * contributed and none stood aside: the moot cannot go on (every model call fails the
     * same way), so it ends at once. An agent that stood aside answered without failing, so
     * the thread is not an infrastructure failure and synthesis still runs.
     */
    // Visible for testing
    static Optional<FailureCause> unanimousCause(ThreadState state) {
        if (!hasNoContribution(state) || !state.standAsideSignals.isEmpty()) {
            return Optional.empty();
        }
        return FailureCause.unanimous(failureTypes(state));
    }

    /** The failureType each failed agent published; empty text for an agent whose signal named none. */
    private static List<String> failureTypes(ThreadState state) {
        return state.failureSignals.keySet().stream().map(agent -> state.failureTypes.getOrDefault(agent, "")).toList();
    }

    private static boolean hasNoContribution(ThreadState state) {
        return state.agreeSignals.isEmpty() && state.concernSignals.isEmpty() && state.blockSignals.isEmpty()
                && !state.failureSignals.isEmpty();
    }

    /**
     * Close the thread with the cause as the answer, without the synthesis call, when every
     * agent failed for the same infrastructure reason: the coordinator's own model call would
     * fail the same way. Returns true when it closed the thread.
     */
    private boolean closeForInfrastructure(ThreadState state, Instant synthesisStart) {
        var cause = unanimousCause(state);
        if (cause.isEmpty()) {
            return false;
        }
        log.info("Thread {} - every agent failed with {}; answering with the cause", state.threadId, cause.get().id());
        state.failureCause = cause.get();
        return closeWith(state, synthesisStart, cause.get().answer(), OUTCOME_INFRASTRUCTURE);
    }

    /**
     * Close the thread with the capacity answer instead of running the synthesis
     * LLM when no agent contributed because of accelerator capacity. Returns true when it
     * closed the thread.
     */
    private boolean closeForCapacity(ThreadState state, Instant synthesisStart) {
        String capacity = capacityMessage(state);
        if (capacity == null) {
            return false;
        }
        log.info("Thread {} - no contribution and agents could not get an accelerator; answering with the capacity message",
                state.threadId);
        return closeWith(state, synthesisStart, capacity, CoordinatorWire.CAPACITY);
    }

    /** The agreeing contributions by agent, each as its findings are judged ({@link MessageRecord#findingText}). */
    static Map<String, String> agreedFindings(ThreadState state) {
        var findings = new java.util.LinkedHashMap<String, String>();
        state.agreeSignals.forEach((agent, content) -> findings.put(agent, state.messages.stream()
                .filter(m -> agent.equals(m.agentName) && content.equals(m.content))
                .map(MessageRecord::findingText).findFirst()
                .orElseGet(() -> state.secondBrief.taken() ? reportsIn(state, agent, content) : content)));
        return findings;
    }

    /** The findings of the reports that stand side by side in {@code content}, or the content itself. */
    private static String reportsIn(ThreadState state, String agent, String content) {
        var parts = state.messages.stream()
                .filter(m -> agent.equals(m.agentName) && !m.replaced() && FINDING_TYPES.contains(m.messageType))
                .filter(m -> !m.content.isBlank() && content.contains(m.content))
                .map(MessageRecord::findingText).distinct().collect(java.util.stream.Collectors.joining(SecondBrief.REPORT_BREAK));
        return parts.isEmpty() ? content : parts;
    }

    private List<DiscussionFacts.Message> discussionMessages(ThreadState state) {
        return state.messages.stream().filter(m -> !m.replaced())
                .map(m -> new DiscussionFacts.Message(m.agentName, m.messageType,
                        claimsWiring.reading().withoutClaims(m.findingText(), m.evidence))).toList();
    }

    /**
     * The thread's messages with their text as sent, so a claims block counts as what its author wrote.
     * The answers of other crews count only when one of them settled with an answer.
     */
    private static List<DiscussionFacts.Message> tableMessages(ThreadState state) {
        return state.messages.stream()
                .filter(m -> !m.replaced() && (state.peerAnswered || !MSG_PEER_ANSWER.equals(m.messageType)))
                .map(m -> new DiscussionFacts.Message(m.agentName, m.messageType, m.findingText())).toList();
    }

    /**
     * The one decision for a discussion that holds no fact although tools ran (see
     * {@link DiscussionFacts}): a synthesizer with nothing to answer from invents, so the stored
     * results of the successful calls are read for it ({@link StoredResults}) and returned as text
     * to append to the discussion; when none can be shown, the thread is closed here with the
     * no-data answer for the reason the read found, without the model, and null is returned. Both
     * end with the lines for the results nobody has read ({@link UnreadResults}); when the discussion
     * holds facts and nothing is unread, the string is empty. A discussion that holds contributions
     * and no fact although no tool ran is closed here as not answered, without the model.
     */
    private String storedResultsForSynthesis(ThreadState state, Instant synthesisStart) {
        if (!DiscussionFacts.noData(discussionMessages(state))) {
            if (DiscussionFacts.onlyWithoutFindings(tableMessages(state))) {
                log.info("Thread {} - every contribution is without findings; closing as not answered, without the "
                        + "synthesis call", state.threadId);
                closeWith(state, synthesisStart,
                        DiscussionFacts.noAnswerText(state.userQuery) + notReadNotice(state),
                        CoordinatorWire.NO_ANSWER);
                return null;
            }
            return UnreadResults.view(state.messages, () -> storedSource(state), Set.of(), state.readings.readKeys(),
                    state.readings.silentKeys());
        }
        var read = new StoredResults(natsProvider, chatService).read(state.threadId);
        if (read.status() == StoredResults.Status.READ) {
            return "\n" + read.text() + UnreadResults.view(state.messages, () -> storedSource(state), read.whole(),
                    state.readings.readKeys(), state.readings.silentKeys());
        }
        log.info("Thread {} - tools ran and no fact could be read ({}); answering that no data was obtained, "
                + "without the synthesis call", state.threadId, read.status());
        closeWith(state, synthesisStart,
                DiscussionFacts.noDataAnswer(state.userQuery, read.status()) + notReadNotice(state),
                CoordinatorWire.NO_DATA);
        return null;
    }

    /** Closes the thread with an answer written in code, without the synthesis call. Always true. */
    private boolean closeWith(ThreadState state, Instant synthesisStart, String answer, String outcome) {
        completeSynthesisPhase(state, resolveChannel(state), answer, synthesisStart, outcome);
        return true;
    }

    /**
     * Resolve the primary channel for a thread, defaulting to "general".
     */
    // Visible for testing
    static String resolveChannel(ThreadState state) {
        return state.primaryChannel != null ? state.primaryChannel : CHANNEL_GENERAL;
    }

    /**
     * Handle waking/ready signals from agents starting from scale-to-zero.
     * These signals have empty threadId — apply to all active threads in EVALUATING or ADVISORY phase.
     */
    private void handleWakeUpSignal(String agentName, String signalType) {
        if (MSG_WAKING.equals(signalType)) {
            applyWakingSignal(agentName);
        } else if (MSG_READY.equals(signalType)) {
            applyReadySignal(agentName);
        }
    }

    /** A waking agent (scaling from zero) gets a generous 60s deadline on its active threads. */
    private void applyWakingSignal(String agentName) {
        long wakingDeadline = System.currentTimeMillis() + WAKING_DEADLINE_MS;
        int affected = 0;
        for (ThreadState state : threads.values()) {
            if (shouldTrackWaking(state, agentName)) {
                state.pendingEvaluations.put(agentName, wakingDeadline);
                events.get().wake(state, agentName, MSG_WAKING, wakingDeadline);
                affected++;
            }
        }
        log.info("Agent {} is waking from scale-to-zero — added to {} active threads (deadline 60s)",
                agentName, affected);
    }

    /** A ready agent (cold start finished) returns to the normal triage-model deadline. */
    private void applyReadySignal(String agentName) {
        long triageDeadline = System.currentTimeMillis()
                + (properties.triageModel().timeoutSeconds() * 1000L);
        int affected = 0;
        for (ThreadState state : threads.values()) {
            if (state.pendingEvaluations.containsKey(agentName)) {
                state.pendingEvaluations.put(agentName, triageDeadline);
                events.get().wake(state, agentName, MSG_READY, triageDeadline);
                affected++;
            }
        }
        log.info("Agent {} is ready after cold start — resumed normal timing on {} threads", agentName, affected);
    }

    /**
     * Whether a waking agent should be tracked on this thread. Only EVALUATING/ADVISORY
     * threads count, and when an inner circle is set, only its members - non-members are
     * silently excluded by the subscriber and never publish a terminal signal, so tracking
     * them would make the coordinator wait out their deadline (3+ min wasted).
     */
    static boolean shouldTrackWaking(ThreadState state, String agentName) {
        if (state.phase != Phase.EVALUATING && state.phase != Phase.ADVISORY) return false;
        return state.innerCircle == null || state.innerCircle.isEmpty()
                || state.innerCircle.contains(agentName);
    }

    /**
     * Returns true when no agent has an active (non-expired) evaluating signal for this thread.
     * The settle timer MUST NOT fire while agents are still doing tool-calling work.
     */
    private boolean canSettle(ThreadState state) {
        long now = System.currentTimeMillis();
        boolean anyPending = state.pendingEvaluations.values().stream()
                .anyMatch(deadline -> deadline > now);
        if (anyPending) {
            log.debug("Thread {} settle blocked — {} agents still evaluating",
                    state.threadId, state.pendingEvaluations.size());
            return false;
        }
        return true;
    }

    /**
     * Minimum tooler agrees that justify concluding while stragglers are
     * still pending. Two concurring toolers with no open concern is enough
     * signal to answer; a lone agree still waits for peers (it might be wrong
     * and a peer might raise a concern). Constant for now; could become a
     * {@code kubemoot.discuss.*} property if domains need to tune it.
     */
    static final int SUFFICIENT_AGREES_THRESHOLD = 2;

    /** Count of agreeing agents that are NOT researchers (researchers don't gate settle). */
    // Visible for testing
    long toolerAgreeCount(ThreadState state) {
        return state.agreeSignals.keySet().stream()
                .filter(name -> !state.researcherAgents.contains(name))
                .count();
    }

    /**
     * True when the discussion has enough substantive agreement to conclude
     * even if some agents are still pending (heartbeating stragglers). Requires:
     * <ul>
     *   <li>≥ {@link #SUFFICIENT_AGREES_THRESHOLD} tooler agrees,</li>
     *   <li>no open concerns or blocks (never abandon a concern mid-flight), and</li>
     *   <li>substantively quiet for {@code settleSeconds} — {@code lastSignalReceived}
     *       is updated only by TERMINAL signals, not heartbeats, so a straggler
     *       that keeps heartbeating does not keep this fresh.</li>
     * </ul>
     * Dropped stragglers' late signals are ignored once the phase advances.
     */
    // Visible for testing
    boolean hasSufficientConsensus(ThreadState state, Instant now) {
        if (!state.concernSignals.isEmpty() || !state.blockSignals.isEmpty()) return false;
        if (state.holdsForTurns()) return false;
        if (toolerAgreeCount(state) < SUFFICIENT_AGREES_THRESHOLD) return false;
        return state.lastSignalReceived != null
                && Duration.between(state.lastSignalReceived, now).getSeconds() >= settleSeconds;
    }

    /** The failure the coordinator records for an agent, or one of its tasks, that missed its deadline. */
    private void recordMissedDeadline(ThreadState state, String agent, Runnable logged) {
        state.failureSignals.put(agent, "Evaluation did not complete within estimated window");
        state.phaseRoster.get().recordTerminalSignal(agent);
        state.lastSignalReceived = Instant.now();
        metrics.evaluationTimedOut();
        logged.run();
        publishSyntheticFailure(agent, state.threadId,
                state.primaryChannel != null ? state.primaryChannel : CHANNEL_GENERAL);
    }

    /** One reading task missed its deadline while its reader is heard from for another. */
    void readingMissed(ThreadState state, ReadingTask task) {
        log.warn("Thread {} - reading task {} of {} timed out, synthesizing failure", state.threadId, task.id(),
                task.reader());
        recordMissedDeadline(state, task.reader(),
                () -> events.get().readingMissed(state, task.reader(), task.id()));
    }

    /**
     * Scan for evaluating agents whose deadline has passed without a terminal signal.
     *
     * FIX #3 of three (2026-05-25): synthesize a {@code failure} signal,
     * not a {@code stand_aside}. An agent that runs past its deadline
     * without producing a terminal signal is, by definition, a failure
     * to complete — distinct from a deliberate stand_aside. Surfacing
     * it as failure lets GapDetector classify it as INFRASTRUCTURE_GAP
     * (existing logic) and the dashboard show it with the distinct
     * `failure` pill rather than the misleading `stand_aside` pill.
     *
     * Counts the timeout in {@code failureSignals} (not standAsideSignals)
     * so the existing settle/gap math sees it correctly.
     */
    private void checkEvaluationTimeouts(ThreadState state) {
        long now = System.currentTimeMillis();
        var missed = new ArrayList<String>();
        state.pendingEvaluations.entrySet().removeIf(entry -> {
            if (entry.getValue() < now && !reading.heardFrom(state, entry.getKey(), now)) {
                String timedOutAgent = entry.getKey();
                log.warn("Thread {} — agent {} evaluation timed out, synthesizing failure",
                        state.threadId, timedOutAgent);
                recordMissedDeadline(state, timedOutAgent, () -> events.get().timedOut(state, timedOutAgent));
                abandonQuestions(state, timedOutAgent, "it missed its deadline");
                missed.add(timedOutAgent);
                return true;
            }
            return false;
        });
        // after the removals: ending a reading sends what waits, which makes its reader pending again
        missed.forEach(agent -> reading.ended(state, agent));
        reading.expire(state, now);
        // Update gauge after all removals are complete
        metrics.setPendingEvaluations(state.pendingEvaluations.size());
    }

    /**
     * Publish a synthetic {@code failure} message on behalf of an agent
     * whose evaluation deadline expired without a terminal signal.
     * Carries failureType=evaluation_timeout so the dashboard and
     * GapDetector can distinguish coordinator-synthesized failures from
     * agent-published ones. Best-effort; never throws.
     */
    private void publishSyntheticFailure(String agentName, String threadId, String channel) {
        publishSyntheticFailure(agentName, threadId, channel, Map.of());
    }

    /** As above, with {@code extra} added to the message's metadata (the round a ratifier missed). */
    private void publishSyntheticFailure(String agentName, String threadId, String channel,
                                         Map<String, Object> extra) {
        try {
            var conn = natsProvider.getConnection();
            if (conn == null) return;

            var meta = new HashMap<String, Object>();
            meta.put("failureType", "evaluation_timeout");
            meta.put(MetaKeys.SYNTHESIZED_BY, MetaKeys.BY_COORDINATOR);
            meta.put("lastError",
                    "Evaluation did not complete within the deadline; agent stopped responding");
            meta.putAll(extra);

            var message = Map.of(
                    FIELD_MESSAGE_ID, UUID.randomUUID().toString(),
                    FIELD_THREAD_ID, threadId,
                    FIELD_AGENT_NAME, agentName,
                    FIELD_MESSAGE_TYPE, MSG_FAILURE,
                    FIELD_CONTENT, "Evaluation timed out — agent did not respond within the deadline",
                    FIELD_CHANNEL, channel,
                    FIELD_TIMESTAMP, Instant.now().toString(),
                    FIELD_METADATA, meta
            );

            String crew = threads.containsKey(threadId) ? threads.get(threadId).crew : null;
            String subject = channelSubject(crew, channel, threadId);
            AgentTrace.publish(conn, subject, mapper.writeValueAsBytes(message));
            log.info("Published synthetic failure for timed-out agent {} on thread {}", agentName, threadId);

        } catch (Exception e) {
            log.debug("Failed to publish synthetic failure for {}: {}", agentName, LogContent.reason(e));
        }
    }

    /**
     * Extract the acceleratorLabel from a signal's metadata — used as the server key for LatencyTracker.
     * Falls back to "unknown" if metadata is absent.
     */
    private static String extractServer(JsonNode msg) {
        String label = msg.has(FIELD_METADATA) ? AcceleratorLabels.read(msg.get(FIELD_METADATA)) : null;
        return label != null && !label.isEmpty() ? label : UNKNOWN_SERVER;
    }

    /**
     * The server whose latency history sets an agent's deadline: the one the signal
     * names, else the one the agent's last timed call ran on, else "unknown".
     */
    // Visible for testing
    String expectedServer(String agentName, JsonNode msg) {
        String named = extractServer(msg);
        return UNKNOWN_SERVER.equals(named) ? lastServerByAgent.getOrDefault(agentName, UNKNOWN_SERVER) : named;
    }

    /**
     * Record observed latency for an agent after a terminal signal arrives.
     * Uses inferenceMs from signal metadata when available; skips when not present.
     *
     * @param deadline the deadline that was set when the evaluating signal arrived,
     *                 or null if this terminal signal had no preceding evaluating signal
     */
    private void recordLatencyFromSignal(String agentName, JsonNode msg, Long deadline) {
        if (deadline == null) return; // No evaluating signal preceded this — nothing to record
        try {
            if (msg.has(FIELD_METADATA) && msg.get(FIELD_METADATA).has(FIELD_INFERENCE_MS)) {
                long inferenceMs = msg.get(FIELD_METADATA).get(FIELD_INFERENCE_MS).asLong();
                if (inferenceMs > 0) {
                    String server = extractServer(msg);
                    latencyTracker.recordLatency(agentName, server, inferenceMs);
                    if (!UNKNOWN_SERVER.equals(server)) {
                        lastServerByAgent.put(agentName, server);
                    }
                }
            }
        } catch (Exception e) {
            log.debug("Failed to record latency for {}: {}", agentName, LogContent.reason(e));
        }
    }

    private void completePending(String threadId, String response) {
        var future = pendingResults.remove(threadId);
        if (future != null) {
            if (response != null) {
                future.complete(response);
            } else {
                future.complete(null);
            }
        }
    }

    /**
     * The label a thread message gets in the coordinator's view of the thread.
     * Unknown types show the upper-cased type with the author.
     */
    static String threadLabel(String messageType, String agentName) {
        if (MSG_PEER_ANSWER.equals(messageType)) {
            return PeerAnswerLabel.coordinator();
        }
        return ThreadLabels.of(messageType, agentName);
    }

    /** For tests: the reading of claims this coordinator uses. */
    void useClaims(ClaimsReading reading) {
        claimsWiring.use(reading);
    }

    String formatThread(ThreadState state) {
        var sb = new StringBuilder();
        sb.append("Discussion thread ").append(state.threadId).append("\n");
        sb.append("Channel: ").append(state.primaryChannel != null ? state.primaryChannel : CHANNEL_GENERAL).append("\n\n");

        var claimsOfThread = claimsWiring.reading().of(state.threadId);
        for (var msg : state.messages) {
            if (msg.replaced()) {
                sb.append(ThreadLabels.earlierFinding(msg.agentName)).append("\n\n");
                continue;
            }
            String label = threadLabel(msg.messageType, msg.agentName);

            sb.append(label).append("\n");
            // Claims that point to their sources: the one reading point of the synthesis (off: the text as sent).
            String shown = claimsOfThread.read(msg.agentName, msg.content, msg.evidence);
            if (!shown.isEmpty()) {
                sb.append(shown).append("\n");
            }
            if (DiscussionFacts.respondedWithoutFindings(msg.messageType, msg.findingText())) {
                sb.append(PromptFiles.section(BLOCKS_FILE, "without-findings")).append("\n");
            }
            sb.append("\n");
        }

        return sb.toString();
    }

    /**
     * Build a signal context preamble for synthesis. Provides structured data
     * so the LLM can evaluate ADL decision rules (e.g., "WHEN 0 toolers contributed").
     */
    // Visible for testing
    static String buildSignalContext(ThreadState state, long toolerAgrees, String resumesJson) {
        var sb = new StringBuilder();
        sb.append("Discussion signals:\n");
        sb.append("- Tooler agrees: ").append(toolerAgrees);
        if (toolerAgrees > 0) {
            var toolers = state.agreeSignals.keySet().stream()
                    .filter(name -> !state.researcherAgents.contains(name))
                    .toList();
            sb.append(" (").append(String.join(", ", toolers)).append(")");
        }
        sb.append("\n");

        long researcherAgrees = state.agreeSignals.keySet().stream()
                .filter(state.researcherAgents::contains).count();
        sb.append("- Researcher agrees: ").append(researcherAgrees);
        if (researcherAgrees > 0) {
            var researchers = state.agreeSignals.keySet().stream()
                    .filter(state.researcherAgents::contains)
                    .toList();
            sb.append(" (").append(String.join(", ", researchers)).append(")");
        }
        sb.append("\n");

        sb.append("- Stand-asides: ").append(state.standAsideSignals.size()).append("\n");
        sb.append("- Concerns: ").append(state.concernSignals.size()).append("\n");
        sb.append("- Blocks: ").append(state.blockSignals.size()).append("\n");
        sb.append("- Failures: ").append(state.failureSignals.size());
        var split = failureSplit(state);
        String unreached = String.join("; ", FailedSourceWording.phrases(resumesJson, split.infrastructure()));
        if (!unreached.isEmpty()) {
            sb.append(" (sources not reached: ").append(unreached).append(")");
        }
        String noAnswer = String.join("; ", FailedSourceWording.phrases(resumesJson, split.agent()));
        if (!noAnswer.isEmpty()) {
            sb.append(" (sources reached without a usable answer: ").append(noAnswer).append(")");
        }
        sb.append("\n");
        if (ReviewConvening.BASIS_NONE.equals(state.reviewBasis)) {
            sb.append("- ").append(PromptFiles.section(BLOCKS_FILE, "review-not-convened")).append("\n");
        }
        appendQuestions(sb, state);
        sb.append(SecondBriefTool.context(state.secondBrief));
        sb.append("Original question: \"").append(state.userQuery).append("\"");
        return sb.toString();
    }

    /** The clarifying questions of the turn, one line each: who asked whom, and what came of it. */
    private static void appendQuestions(StringBuilder sb, ThreadState state) {
        var questions = state.recheck.history();
        if (questions.isEmpty()) {
            return;
        }
        sb.append("- Clarifying questions: ").append(questions.size()).append("\n");
        for (var q : questions) {
            if (q.reengaged()) {
                appendReengagement(sb, q);
                continue;
            }
            sb.append("  - ").append(PromptFiles.render(BLOCKS_FILE, q.isAnswered() ? "question-answered" : "question-open",
                    Map.of("asker", q.asker(), KEY_TARGET, q.target().isEmpty() ? "(no agent)" : q.target(),
                            "text", truncate(q.text(), LOG_PREVIEW_CHARS), KEY_SIGNAL, String.valueOf(q.answerSignal()))))
                    .append("\n");
        }
    }

    /** One line for a concern that re-convened the owner of a domain it touches, and what the owner answered. */
    private static void appendReengagement(StringBuilder sb, RecheckState.Question q) {
        String section;
        if (!q.isAnswered()) {
            section = "reengaged-unanswered";
        } else {
            section = q.answer() == null || q.answer().isBlank() ? "reengaged-no-text" : "reengaged-answered";
        }
        Map<String, String> asked = Map.of("asker", q.asker(), KEY_TARGET, q.target(),
                "text", truncate(q.text(), LOG_PREVIEW_CHARS));
        Map<String, String> answered = Map.of(KEY_TARGET, q.target(), KEY_SIGNAL, String.valueOf(q.answerSignal()),
                "text", q.answer() == null ? "" : truncate(q.answer(), LOG_PREVIEW_CHARS));
        sb.append("  - ").append(PromptFiles.render(BLOCKS_FILE, "reengaged", asked)).append(' ')
                .append(PromptFiles.render(BLOCKS_FILE, section, answered)).append("\n");
    }

    /**
     * The coordinator's system prompt followed by the turn context line: the asker's date and
     * zone as the thread fixed them, and the crew's namespace and name. The prompt is loaded from
     * the file the operator composes from PromptModules, cached after the first successful read.
     */
    String systemPromptFor(ThreadState state) {
        var asker = state.asker.get();
        return TurnContext.appendTo(loadSystemPrompt(),
                chatService.turnContextLine(asker.requester(), asker.principal()));
    }

    String loadSystemPrompt() {
        return ToolListPlaceholder.render(loadRawSystemPrompt(), chatService::getToolNames);
    }

    private String loadRawSystemPrompt() {
        if (systemPromptCache != null) return systemPromptCache;

        var promptFile = properties.systemPromptFile().orElse("");
        if (!promptFile.isEmpty()) {
            try {
                systemPromptCache = Files.readString(Path.of(promptFile));
                log.info("Loaded system prompt from file: {} ({} chars)", promptFile, systemPromptCache.length());
                return systemPromptCache;
            } catch (IOException e) {
                log.warn("Failed to read system prompt file {}: {}", promptFile, LogContent.reason(e));
            }
        }

        // Fallback to inline prompt if no PromptModules configured
        return properties.systemPrompt().orElse("");
    }

    /**
     * Build the USER message for the combined select+brief reasoning call: DATA ONLY.
     *
     * The methodology (how to select the subcommittee, the additive-only framing rule,
     * the Prometheus counterexample, what the brief must contain) lives in the
     * coordinator PromptModule, delivered as the system prompt via loadSystemPrompt().
     * That PromptModule is the ADL-vs-prose experiment variable. Keeping the
     * instructions out of Java honors "all prompt text lives in PromptModules" and
     * keeps the two crews differing ONLY by prompt form, not by hardcoded Java text.
     *
     * This method assembles only what the coordinator reasons over: conversation
     * context, the user question, and the capability catalog, plus a one-line reminder
     * of the JSON shape. Output is parsed via readTree (never records/readValue).
     */
    String buildReasoningSelectPrompt(String userQuery, String resumes, ThreadState state) {
        // The capability catalog is the same for every call of the crew, so the file puts it first: a
        // prompt cache holds it across questions. What changes per call follows it. The words are the
        // prompt file subcommittee-selection.md; the skills field is offered only when the crew has skills.
        String shape = PromptFiles.section(SELECTION_FILE, knownSkillNames.get().isEmpty() ? "shape" : "shape-skills");
        return PromptFiles.render(SELECTION_FILE, "prompt", Map.of(KEY_RESUMES, resumes,
                KEY_HISTORY, historyBlock("select", state.conversationId, CONTEXT_RESPONSE_CHARS),
                FIELD_QUERY, userQuery, "shape", shape));
    }

    /**
     * Legacy advisory prompt - used only in the fallback path when the primary
     * reasoning select+brief call fails. Produces the old
     * {"technologies": [...], "layers": [...], "wisdom": "..."} contract.
     * Kept to preserve fallback channel classification and runTriage input.
     */
    String buildLegacyAdvisoryPrompt(String userQuery, ThreadState state) {
        // The words are the prompt file advisory.md: the fixed guidance leads, ahead of the follow-up
        // context and the query, so a prompt cache holds it across questions.
        return PromptFiles.render("advisory.md", Map.of(
                KEY_HISTORY, historyBlock(MSG_ADVISORY, state.conversationId, CONTEXT_RESPONSE_CHARS), FIELD_QUERY, userQuery));
    }

    // Content as published for a message type. The synthesis is the user-facing
    // terminal answer, so it is delivered WHOLE (no 5000-char bus truncation); every
    // other message type keeps the bus-hygiene cap. It arrives already cleaned
    // (publishable, where it is produced), so nothing is rewritten here.
    // See [[Measurement Integrity - Grade Inflation and Fabrication]].
    static String publishedContent(String messageType, String content) {
        return truncate(content, MSG_SYNTHESIS.equals(messageType) ? SYNTHESIS_CONTENT_CHARS : PUBLISHED_CONTENT_CHARS);
    }

    // Visible for testing
    void publishToThread(String threadId, String channel, String content, String messageType) {
        publishToThread(threadId, channel, content, messageType, Map.of());
    }

    /** As {@link #publishToThread(String, String, String, String)}, with {@code metadata} when it is not empty. */
    void publishToThread(String threadId, String channel, String content, String messageType,
                         Map<String, Object> metadata) {
        try {
            var thread = threads.get(threadId);
            String derivedId = events.get().messageId(thread, CoordinatorEvent.SYNTHESIS_DONE, messageType);
            var message = new HashMap<String, Object>(Map.of(
                    FIELD_MESSAGE_ID, DerivedIds.idOrRandom(derivedId),
                    FIELD_THREAD_ID, threadId,
                    FIELD_AGENT_NAME, properties.agentName(),
                    FIELD_MESSAGE_TYPE, messageType,
                    FIELD_CONTENT, publishedContent(messageType, content),
                    FIELD_CHANNEL, channel,
                    FIELD_TIMESTAMP, Instant.now().toString()
            ));
            if (!metadata.isEmpty()) {
                message.put(FIELD_METADATA, metadata);
            }

            byte[] payload = mapper.writeValueAsBytes(message);

            // Synthesis must reach ALL agents (not just the primary channel) so they
            // add the threadId to closedThreads and stop heartbeating.
            String crew = thread != null ? thread.crew : null;
            boolean synthesis = MSG_SYNTHESIS.equals(messageType);
            List<String> subjects = synthesis
                    ? answerSubjects(crew, channel, threadId)
                    : List.of(channelSubject(crew, channel, threadId));
            // The answer is the one message a restart of NATS must not lose, so it waits for NATS.
            boolean sent = outage.run(messageType + " of thread " + threadId, js -> {
                for (String subject : subjects) {
                    DerivedIds.publishAcked(js, subject, payload, derivedId);
                }
            }, waitOf(thread));
            if (sent) {
                log.info("Published {} to {} for thread {}", messageType, synthesis ? "broadcast+" + channel : channel, threadId);
            }

        } catch (Exception e) {
            log.debug("Failed to publish to thread: {}", LogContent.reason(e));
        }
    }

    /** The outage wait of the close in progress on {@code state}, or a new one when it has none. */
    private OutageBackoff.Wait waitOf(ThreadState state) {
        OutageBackoff.Wait wait = state != null ? state.closeWait.get() : null;
        return wait != null ? wait : outage.startWait();
    }

    /** The broadcast subject, and the channel's when the answer was asked on a channel. */
    private List<String> answerSubjects(String crew, String channel, String threadId) {
        return CHANNEL_BROADCAST.equals(channel)
                ? List.of(broadcastSubject(crew, threadId))
                : List.of(broadcastSubject(crew, threadId), channelSubject(crew, channel, threadId));
    }

    /** The gap in words, as the gap_detected signal states it. */
    // Visible for testing
    static String gapReason(GapType gapType) {
        return switch (gapType) {
            case TOOL_GAP -> "Toolers exist but lack tools";
            case INFRASTRUCTURE_GAP -> "Toolers exist but their tools/MCP/model failed (infrastructure issue)";
            case GATHER_GAP -> "Toolers reached their tools but could not get a usable answer from them";
            case TOOLER_GAP -> "No tooler could answer the query";
            default -> "Gap detected";
        };
    }

    private void publishGapDetected(String threadId, String channel, String userQuery,
                                     Map<String, String> concerns, GapType gapType) {
        try {
            var conn = natsProvider.getConnection();
            if (conn == null) return;

            // Metadata reflects the actual GapType — distinct messages for
            // TOOL_GAP (toolers named the missing tool via concern),
            // INFRASTRUCTURE_GAP (toolers tried but their tools/MCP
            // failed), and TOOLER_GAP (no relevant expertise at the
            // table). Observed 2026-05-26 that the previous binary
            // "concerns vs no concerns" mis-labelled INFRASTRUCTURE_GAP
            // as TOOLER_GAP in both the log AND the gap_detected
            // metadata — confusing dashboards and downstream consumers.
            var metadata = new HashMap<String, Object>();
            metadata.put(MetaKeys.GAP_TYPE, gapType.name());
            metadata.put(FIELD_REASON, gapReason(gapType));
            if (gapType == GapType.TOOL_GAP && concerns != null && !concerns.isEmpty()) {
                metadata.put("toolGapConcerns", concerns);
            }

            var message = Map.of(
                    FIELD_MESSAGE_ID, UUID.randomUUID().toString(),
                    FIELD_THREAD_ID, threadId,
                    FIELD_AGENT_NAME, properties.agentName(),
                    FIELD_MESSAGE_TYPE, "gap_detected",
                    FIELD_CONTENT, userQuery != null ? userQuery : "",
                    FIELD_CHANNEL, channel,
                    FIELD_TIMESTAMP, Instant.now().toString(),
                    FIELD_METADATA, metadata
            );

            String crew = threads.containsKey(threadId) ? threads.get(threadId).crew : null;
            String subject = broadcastSubject(crew, threadId);
            AgentTrace.publish(conn, subject, mapper.writeValueAsBytes(message));
            log.info("Published gap_detected ({}) for thread {} to trigger onboarding evaluation",
                    gapType.name().toLowerCase().replace("_", "-"),
                    threadId);

        } catch (Exception e) {
            log.debug("Failed to publish gap_detected: {}", LogContent.reason(e));
        }
    }

    /**
     * Lists a call the coordinator made in the thread's receipt, with its placement,
     * when the scheduler placed it. A missing thread or call is ignored.
     */
    private void recordPlacedCall(ThreadState state, String phase, ChatService.SimpleLlmResult result) {
        var use = result == null ? null : result.modelUse();
        if (state == null || use == null || use.call() == null) {
            return;
        }
        ObjectNode call = mapper.valueToTree(use.call().snapshot(true));
        call.put("agent", properties.agentName());
        call.put("phase", phase);
        state.receipt.recordCall(call);
    }

    /** The thread's receipt as of now, with the coordinator's own tokens and how many agents it selected. */
    // Visible for testing
    ObjectNode receiptFor(ThreadState state) {
        Set<String> circle = state.innerCircle;
        return state.receipt.build(mapper, Instant.now(), circle == null ? 0 : circle.size(),
                state.advisoryInputTokens + state.triageInputTokens + state.synthesisInputTokens,
                state.advisoryOutputTokens + state.triageOutputTokens + state.synthesisOutputTokens);
    }

    /** The state of {@code threadId}, or null; for tests. */
    ThreadState threadForTest(String threadId) {
        return threads.get(threadId);
    }

    // Visible for testing
    void publishThreadClose(String threadId, String channel) {
        publishThreadClose(threadId, channel, false);
    }

    /** {@code stopped} marks the close of a turn a person stopped. */
    void publishThreadClose(String threadId, String channel, boolean stopped) {
        try {
            // Build token totals metadata for observability
            var tokenMetadata = new HashMap<String, Object>();
            var state = threads.get(threadId);
            if (state != null) {
                tokenMetadata.put("receipt", receiptFor(state));
                if (state.reviewSkipped != null) {
                    tokenMetadata.put(FIELD_REVIEW_SKIPPED, state.reviewSkipped);
                }
                ReadingReport.close(this, state, tokenMetadata);
                SecondBrief.close(state, tokenMetadata);
                tokenMetadata.put(FIELD_EXTRA_ROUNDS, state.recheck.extraRounds());
                tokenMetadata.put(FIELD_EXTRA_ROUNDS_CHANGED, state.recheck.extraRoundsChanged());
                tokenMetadata.put("totalTokens", Map.of(
                        MSG_ADVISORY, Map.of(TOKENS_IN, state.advisoryInputTokens, TOKENS_OUT, state.advisoryOutputTokens),
                        "triage", Map.of(TOKENS_IN, state.triageInputTokens, TOKENS_OUT, state.triageOutputTokens),
                        MSG_SYNTHESIS, Map.of(TOKENS_IN, state.synthesisInputTokens, TOKENS_OUT, state.synthesisOutputTokens)
                ));
            }

            var close = new HashMap<String, Object>();
            String derivedId = events.get().closeMessageId(state);
            close.put(FIELD_MESSAGE_ID, DerivedIds.idOrRandom(derivedId));
            close.put(FIELD_THREAD_ID, threadId);
            close.put(FIELD_AGENT_NAME, properties.agentName());
            close.put(FIELD_MESSAGE_TYPE, MSG_THREAD_CLOSE);
            close.put(FIELD_CONTENT, "");
            close.put(FIELD_CHANNEL, channel);
            close.put(FIELD_TIMESTAMP, Instant.now().toString());
            if (stopped) {
                tokenMetadata.put(FIELD_OUTCOME, OUTCOME_STOPPED);
            }
            if (!tokenMetadata.isEmpty()) {
                close.put(FIELD_METADATA, tokenMetadata);
            }

            byte[] payload = mapper.writeValueAsBytes(close);

            // Publish to broadcast so ALL agents see thread_close regardless of channel.
            // thread_start goes to broadcast — thread_close must too, otherwise agents on
            // other channels never learn the thread is closed and heartbeats continue forever.
            String crew = threads.containsKey(threadId) ? threads.get(threadId).crew : null;
            // Also to the primary channel for channel-specific consumers.
            List<String> subjects = answerSubjects(crew, channel, threadId);
            outage.run("thread_close of thread " + threadId, js -> {
                for (String subject : subjects) {
                    DerivedIds.publishAcked(js, subject, payload, derivedId);
                }
            }, waitOf(state));
        } catch (Exception e) {
            log.debug("Failed to publish thread close: {}", LogContent.reason(e));
        }
    }

    // --- Triage subcommittee selection ---

    /** Parsed result from the triage LLM call. */
    record TriageResult(List<SelectedAgent> agents, double overallConfidence) {
        record SelectedAgent(String name, double confidence, String reason) {}
    }

    /**
     * Run the triage LLM call to select a subcommittee of agents for this thread.
     * On failure, logs a warning and proceeds without inner circle (all agents participate).
     *
     * When a resume search endpoint is configured, attempts semantic pre-filtering first:
     * the user query is embedded and matched against agent resume vectors in pgvector.
     * If semantic search returns results, only those pre-selected resumes are sent to the
     * LLM for final triage, reducing prompt size and improving relevance.
     * Falls back to the full ConfigMap-loaded resumes on any error.
     */
    private void runTriage(ThreadState state, List<String> technologies, String wisdom) {
        var resumeData = loadResumesForTriage(state);
        if (resumeData.resumes == null || resumeData.resumes.isEmpty()) {
            log.info("Thread {} — no crew resumes available, skipping triage (all agents participate)",
                    state.threadId);
            return;
        }

        try {
            String triagePrompt = buildTriagePrompt(state.userQuery, technologies, wisdom,
                    resumeData.resumes, state, resumeData.semanticPreFiltered);
            String systemPrompt = systemPromptFor(state);

            long triageStart = System.currentTimeMillis();
            // Subcommittee selection is classification, not reasoning — run it on the
            // fast triage model (model tiering) when configured; else the default.
            var triageResult = chatService.hasDistinctTriageModel()
                    ? chatService.triageChatWithTokens(systemPrompt, triagePrompt)
                    : chatService.simpleLlmCallWithTokens(systemPrompt, triagePrompt);
            long triageMs = System.currentTimeMillis() - triageStart;

            recordTriageMetrics(state, triageResult, triageMs);
            applyTriageResult(state, triageResult, triageMs);

        } catch (Exception e) {
            log.warn("Thread {} — triage failed, all agents participate: {}", state.threadId, LogContent.reason(e));
        }
    }

    private record ResumeData(String resumes, boolean semanticPreFiltered) {}

    private ResumeData loadResumesForTriage(ThreadState state) {
        if (resumeSearchClient != null) {
            try {
                var searchResults = resumeSearchClient.searchResumes(state.userQuery, 5);
                if (searchResults != null && !searchResults.isEmpty()) {
                    log.info("Thread {} — using {} semantically pre-filtered resumes for triage",
                            state.threadId, searchResults.size());
                    extractAgentNamesFromSearchResults(searchResults);
                    return new ResumeData("[" + String.join(",", searchResults) + "]", true);
                }
            } catch (Exception e) {
                log.debug("Thread {} — semantic resume search failed, falling back to ConfigMap: {}",
                        state.threadId, LogContent.reason(e));
            }
        }
        return new ResumeData(loadCrewResumes(), false);
    }

    private void recordTriageMetrics(ThreadState state, ChatService.SimpleLlmResult triageResult, long triageMs) {
        recordPlacedCall(state, PHASE_SELECTION, triageResult);
        state.triageInputTokens = triageResult.inputTokens();
        state.triageOutputTokens = triageResult.outputTokens();
        metrics.triageCompleted(Duration.ofMillis(triageMs), 0);
        metrics.recordCoordinatorTokens(
                state.advisoryInputTokens + triageResult.inputTokens(),
                state.advisoryOutputTokens + triageResult.outputTokens());
    }

    private void applyTriageResult(ThreadState state, ChatService.SimpleLlmResult triageResult, long triageMs) {
        var parsed = parseTriageResult(triageResult.text());
        if (parsed == null) {
            log.warn("Thread {} — triage returned unparseable JSON, all agents participate ({})",
                    state.threadId, LogContent.size(triageResult.text()));
            LogContent.debug(log, "Thread {} triage response: {}", state.threadId,
                    truncate(triageResult.text(), LOG_PREVIEW_CHARS));
            return;
        }

        var validAgents = validateAgentNames(parsed.agents());
        state.innerCircle = ConcurrentHashMap.newKeySet();
        for (var agent : validAgents) {
            state.innerCircle.add(agent.name());
        }
        state.triageConfidence = parsed.overallConfidence();

        metrics.triageCompleted(Duration.ofMillis(triageMs), validAgents.size());

        log.info("Thread {} — triage selected {} agents (confidence={}) in {}ms: {}",
                state.threadId, validAgents.size(), String.format("%.2f", parsed.overallConfidence()),
                triageMs, state.innerCircle);

        publishTriageResult(state, validAgents, parsed.overallConfidence(), triageMs,
                triageResult.inputTokens(), triageResult.outputTokens());
    }

    /**
     * Extract known agent names from semantic search results for validation.
     */
    private List<String> extractAgentNamesFromSearchResults(List<String> searchResults) {
        var names = new ArrayList<String>();
        for (var content : searchResults) {
            // Content is resume text formatted as "Agent: {name}\nDescription: ..."
            // produced by BuildResumeText() in the operator.
            // Also try JSON parsing as fallback if the content is JSON.
            if (content.startsWith("Agent: ")) {
                var firstLine = content.split("\n")[0];
                var name = firstLine.substring("Agent: ".length()).trim();
                if (!name.isEmpty()) {
                    names.add(name);
                }
            } else {
                try {
                    var node = mapper.readTree(content);
                    if (node.has(FIELD_NAME)) {
                        names.add(node.get(FIELD_NAME).asText());
                    }
                } catch (Exception e) {
                    log.debug("Could not parse resume content ({})", LogContent.size(content));
                    LogContent.debug(log, "Resume content: {}", content.substring(0, Math.min(RESUME_PARSE_LOG_CHARS, content.length())));
                }
            }
        }
        if (!names.isEmpty()) {
            knownAgentNames.set(List.copyOf(names));
        }
        return names;
    }

    /**
     * The earlier turns of the conversation under the heading of {@code section} in
     * conversation-context.md, each answer cut to {@code answerChars}; empty for a first turn.
     */
    private String historyBlock(String section, String conversationId, int answerChars) {
        var context = buildConversationContext(conversationId);
        if (context.isEmpty()) {
            return "";
        }
        var sb = new StringBuilder(PromptFiles.section(CONTEXT_FILE, section)).append("\n");
        for (var turn : context) {
            sb.append("Q: ").append(turn.get(FIELD_QUERY)).append("\n");
            sb.append("A: ").append(truncate(turn.get(FIELD_RESPONSE), answerChars)).append("\n\n");
        }
        return sb.toString();
    }

    /**
     * Build the triage prompt that asks the LLM to select a subcommittee.
     * When semanticPreFiltered is true, the prompt notes that resumes were pre-selected
     * by semantic relevance to help the LLM focus on the best candidates.
     */
    String buildTriagePrompt(String userQuery, List<String> technologies,
                                      String wisdom, String resumes, ThreadState state,
                                      boolean semanticPreFiltered) {
        // The words are the prompt file triage.md. The resumes are the crew's own catalog (unless a
        // semantic pre-filter chose them for this question), so they lead: a prompt cache holds them.
        String heading = PromptFiles.section(TRIAGE_FILE, semanticPreFiltered ? "resumes-preselected" : KEY_RESUMES);
        return PromptFiles.render(TRIAGE_FILE, "prompt", Map.of("resumes_heading", heading, KEY_RESUMES, resumes,
                KEY_HISTORY, historyBlock("triage", state.conversationId, SELECTION_CONTEXT_RESPONSE_CHARS),
                FIELD_QUERY, userQuery, FIELD_TECHNOLOGIES, technologies != null ? String.join(", ", technologies) : "none",
                FIELD_WISDOM, wisdom != null ? wisdom : ""));
    }

    /**
     * Parse triage LLM response into a TriageResult.
     * Returns null if the response is not valid JSON.
     */
    TriageResult parseTriageResult(String response) {
        if (response == null || response.isEmpty()) return null;
        try {
            var node = mapper.readTree(JsonReply.body(response));
            double overallConfidence = node.has(FIELD_OVERALL_CONFIDENCE)
                    ? node.get(FIELD_OVERALL_CONFIDENCE).asDouble(0.5) : 0.5;

            var agents = new ArrayList<TriageResult.SelectedAgent>();
            if (node.has(FIELD_AGENTS) && node.get(FIELD_AGENTS).isArray()) {
                for (var agentNode : node.get(FIELD_AGENTS)) {
                    var agent = parseSelectedAgent(agentNode);
                    if (agent != null) agents.add(agent);
                }
            }
            return new TriageResult(agents, overallConfidence);
        } catch (Exception e) {
            log.debug("Failed to parse triage JSON: {}", LogContent.reason(e));
            return null;
        }
    }

    /** Parse one triage agent node; null when it has no usable name. */
    static TriageResult.SelectedAgent parseSelectedAgent(JsonNode agentNode) {
        String name = agentNode.has(FIELD_NAME) ? agentNode.get(FIELD_NAME).asText() : null;
        if (name == null || name.isEmpty()) return null;
        double confidence = agentNode.has(FIELD_CONFIDENCE) ? agentNode.get(FIELD_CONFIDENCE).asDouble(0.5) : 0.5;
        String reason = agentNode.has(FIELD_REASON) ? agentNode.get(FIELD_REASON).asText("") : "";
        return new TriageResult.SelectedAgent(name, confidence, reason);
    }

    /**
     * Validate agent names against known crew resumes.
     * Drops hallucinated names that don't match any real agent.
     */
    private List<TriageResult.SelectedAgent> validateAgentNames(List<TriageResult.SelectedAgent> agents) {
        var known = knownAgentNames.get();
        if (known.isEmpty()) {
            return agents; // Can't validate without known names
        }
        var idle = idleAnalysts(loadCrewResumes());
        var validated = new ArrayList<TriageResult.SelectedAgent>();
        for (var agent : agents) {
            if (idle.contains(agent.name())) {
                log.info("Triage selected analyst '{}', which has no turn in a crew that never reviews - dropping",
                        agent.name());
            } else if (known.contains(agent.name())) {
                validated.add(agent);
            } else {
                log.warn("Triage selected unknown agent '{}' — dropping (hallucinated name)", agent.name());
            }
        }
        return validated;
    }

    /**
     * Load crew resumes from ConfigMap-mounted file.
     * Cached after first successful read. Also extracts known agent names for validation.
     */
    String loadCrewResumes() {
        synchronized (crewResumesLock) {
            return loadCrewResumesLocked();
        }
    }

    private String loadCrewResumesLocked() {
        if (crewResumesCache != null && crewResumesFromFile) return crewResumesCache;
        if (crewResumesCache == null) {
            String fromFile = readCrewResumesFile();
            if (fromFile != null) {
                extractAgentNamesFromResumes(fromFile);
                crewResumesFromFile = true;
                crewResumesCache = fromFile;
                return crewResumesCache;
            }
        }
        return loadCrewResumesFromKv();
    }

    /** The mounted crew resumes file (legacy/optional), or null when absent. */
    private String readCrewResumesFile() {
        try {
            var path = Path.of(crewResumesPath);
            if (Files.exists(path)) {
                return Files.readString(path);
            }
        } catch (IOException | InvalidPathException e) {
            log.warn("Failed to read crew resumes file {}: {}", crewResumesPath, LogContent.reason(e));
        }
        return null;
    }

    /**
     * The NATS KV capability catalog (operator-maintained), key = <namespace>.<crew>:
     * the grounding source for reasoning-based selection when no file is mounted (the
     * common case). Returns the RAW full catalog; the reasoning path compacts it via
     * compactCatalog(). The entry's revision is checked on every call and the catalog
     * reloaded only when it changed; a failed or empty read keeps the last known one.
     */
    private String loadCrewResumesFromKv() {
        String crew = properties.crew().orElse(null);
        if (crew == null || crew.isEmpty()) {
            log.debug("No crew configured; cannot load capability catalog from KV");
            return crewResumesCache;
        }
        try {
            var conn = natsProvider.getConnection();
            if (conn == null) return crewResumesCache;
            String bucket = natsProvider.scope().resumesBucket();
            var entry = conn.keyValue(bucket).get(natsProvider.scope().resumesKey());
            if (entry == null || entry.getValue() == null) {
                log.info("Crew capability catalog for '{}' not found in KV bucket {}", crew, bucket);
                return crewResumesCache;
            }
            if (crewResumesCache != null && entry.getRevision() == crewResumesRevision) {
                return crewResumesCache;
            }
            String raw = new String(entry.getValue(), java.nio.charset.StandardCharsets.UTF_8);
            extractAgentNamesFromResumes(raw);
            boolean reload = crewResumesCache != null;
            crewResumesCache = raw;
            crewResumesRevision = entry.getRevision();
            log.info("{} crew capability catalog for '{}' from NATS KV ({} agents, revision {})",
                    reload ? "Reloaded" : "Loaded", crew, knownAgentNames.get().size(), crewResumesRevision);
            return crewResumesCache;
        } catch (Exception e) {
            log.warn("Failed to load crew capability catalog for '{}' from KV: {}", crew, LogContent.reason(e));
            return crewResumesCache;
        }
    }

    /**
     * The capability catalog the coordinator reasons over: narrowed to the pre-filter
     * candidate agents when the resume search ranked some, or the full crew when it
     * returned nothing (null). preFilterCandidates only ever returns null or a non-empty
     * list, so a non-null candidates list always narrows.
     */
    String buildAdvisoryCatalog(String rawResumes, List<String> candidates) {
        var idle = idleAnalysts(rawResumes);
        if (candidates != null) {
            return compactCatalog(rawResumes, new LinkedHashSet<>(CrewAnalysts.convenable(candidates, idle)));
        }
        return idle.isEmpty() ? compactCatalog(rawResumes)
                : compactCatalog(rawResumes, CrewAnalysts.namesExcept(readResumes(rawResumes), idle));
    }

    /**
     * The analysts that would get no turn: every analyst of a crew whose archetype never reviews, since an
     * analyst acts only in the review; none otherwise. The coordinator is not offered them, so it does not
     * convene an agent that stays silent, or leave a question to one, and one it names anyway is dropped.
     */
    // Visible for testing
    Set<String> idleAnalysts(String rawResumes) {
        return reviewPolicy.when() == ReviewConvening.When.NEVER ? analystNamesFromResumes(rawResumes) : Set.of();
    }

    /**
     * Compact a full crew-resumes JSON array (each entry carries the agent's bulky
     * prompt) into a lean coordinator-reasoning catalog: one line per agent with
     * name, optional role, description, and tools. Dropping the per-agent prompt
     * keeps the catalog small enough to reason over without degrading tool
     * selection. readTree only - never records/readValue (GraalVM native).
     */
    String compactCatalog(String rawJson) {
        return compactCatalog(rawJson, null);
    }

    /**
     * Compact the crew resumes to the capability catalog the coordinator reasons over.
     * When {@code keepAgents} is non-null, only agents whose name is in the set are
     * included (the RAG pre-filter narrows the candidate set before the reasoning call,
     * so the coordinator reasons over the ~top-K relevant agents, not all 23). Skills
     * are ALWAYS kept - they are not agents the pre-filter ranks. A null set keeps
     * every agent (the full catalog, used as the fallback when the resume search is
     * unavailable).
     */
    String compactCatalog(String rawJson, Set<String> keepAgents) {
        if (rawJson == null || rawJson.isBlank()) return null;
        try {
            var arr = mapper.readTree(rawJson);
            if (!arr.isArray() || arr.isEmpty()) return null;
            var agentSb = new StringBuilder();
            var skillSb = new StringBuilder();
            for (var node : arr) {
                appendCatalogNode(agentSb, skillSb, node, keepAgents);
            }
            if (agentSb.length() == 0 && skillSb.length() == 0) return null;
            return buildCatalogString(agentSb, skillSb);
        } catch (Exception e) {
            log.warn("Failed to compact crew capability catalog: {}", LogContent.reason(e));
            return null;
        }
    }

    /** Dispatch one resume node into the agent or skill buffer; skip an agent the
     *  RAG pre-filter excluded. Skills are always kept. */
    private static void appendCatalogNode(StringBuilder agentSb, StringBuilder skillSb,
            JsonNode node, Set<String> keepAgents) {
        if (isSkillNode(node)) {
            appendSkillCatalogEntry(skillSb, node);
        } else if (keepAgentNode(node, keepAgents)) {
            appendCatalogEntry(agentSb, node);
        }
    }

    /** True when the agent is in the pre-filtered candidate set (or no filter applies). */
    private static boolean keepAgentNode(JsonNode node, Set<String> keepAgents) {
        return keepAgents == null || keepAgents.contains(node.path(FIELD_NAME).asText(""));
    }

    /** Append one capability-catalog line: "- name [role]: description Tools: a, b." */
    static void appendCatalogEntry(StringBuilder sb, JsonNode node) {
        String name = node.path(FIELD_NAME).asText("");
        if (name.isEmpty()) return;
        sb.append("- ").append(name);
        String role = node.path(FIELD_ROLE).asText("");
        if (!role.isEmpty() && !ROLE_TOOLER.equals(role)) {
            sb.append(" [").append(role).append("]");
        }
        String desc = node.path(FIELD_DESCRIPTION).asText("");
        if (!desc.isEmpty()) sb.append(": ").append(desc);
        var toolsNode = node.path(FIELD_TOOLS);
        if (toolsNode.isArray() && !toolsNode.isEmpty()) {
            var tools = new ArrayList<String>();
            toolsNode.forEach(t -> tools.add(t.asText()));
            sb.append(" Tools: ").append(String.join(", ", tools)).append(".");
        }
        sb.append("\n");
    }

    /** True when the node represents a skill (kind=skill field present). */
    static boolean isSkillNode(JsonNode node) {
        return KIND_SKILL.equals(node.path(FIELD_KIND).asText(""));
    }

    /** Append one skill line: "- <name>: <description>" to the skills buffer. */
    static void appendSkillCatalogEntry(StringBuilder sb, JsonNode node) {
        String name = node.path(FIELD_NAME).asText("");
        if (name.isEmpty()) return;
        sb.append("- ").append(name);
        String desc = node.path(FIELD_DESCRIPTION).asText("");
        if (!desc.isEmpty()) sb.append(": ").append(desc);
        sb.append("\n");
    }

    /** Combine agent and skill sections into the final catalog string. */
    static String buildCatalogString(StringBuilder agentSb, StringBuilder skillSb) {
        if (skillSb.length() == 0) return agentSb.toString();
        var result = new StringBuilder(agentSb);
        result.append("\n").append(SKILLS_CATALOG_HEADER).append("\n");
        result.append(skillSb);
        return result.toString();
    }

    /**
     * Extract known agent and skill names from the JSON resumes array for validation.
     * Agent entries (no kind field) go to knownAgentNames; skill entries (kind=skill)
     * go to knownSkillNames. Both lists are replaced atomically.
     */
    private void extractAgentNamesFromResumes(String resumesJson) {
        try {
            var resumesNode = mapper.readTree(resumesJson);
            if (!resumesNode.isArray()) return;
            var agentNames = new ArrayList<String>();
            var skillNames = new ArrayList<String>();
            for (var node : resumesNode) {
                if (!node.has(FIELD_NAME)) continue;
                String name = node.get(FIELD_NAME).asText();
                if (isSkillNode(node)) {
                    skillNames.add(name);
                } else {
                    agentNames.add(name);
                }
            }
            knownAgentNames.set(List.copyOf(agentNames));
            knownSkillNames.set(List.copyOf(skillNames));
            log.info("Extracted {} known agent names and {} known skill names from crew capability catalog",
                    agentNames.size(), skillNames.size());
        } catch (Exception e) {
            log.debug("Could not parse agent names from resumes: {}", LogContent.reason(e));
        }
    }

    /**
     * Names of analyst-role agents in the crew capability catalog. Used to scope
     * review_ready to the analyst subset of the coordinator's selected
     * subcommittee (innerCircle), so only domain-relevant analysts review instead
     * of all of them. Researchers and toolers are intentionally excluded - only
     * role == "analyst". See [[Coordinator Domain-Scoped Analyst Subcommittee]].
     */
    Set<String> analystNamesFromResumes() {
        return analystNamesFromResumes(loadCrewResumes());
    }

    /**
     * The analyst subset of the selected subcommittee: the agents present in BOTH
     * innerCircle and analystNames, in iteration order. Empty when no analysts were
     * selected (or the selection was
     * a broadcast / failed), in which case the caller leaves review_ready un-gated so
     * all analysts review (the prior behavior). See [[Coordinator Domain-Scoped Analyst Subcommittee]].
     */
    static List<String> analystCircleFrom(Set<String> innerCircle, Set<String> analystNames) {
        var result = new ArrayList<String>();
        if (innerCircle == null || analystNames == null || analystNames.isEmpty()) return result;
        for (String name : innerCircle) {
            if (analystNames.contains(name)) result.add(name);
        }
        return result;
    }

    /** Parse analyst-role agent names from a crew resumes JSON array. */
    Set<String> analystNamesFromResumes(String raw) {
        var analysts = new HashSet<String>();
        try {
            if (raw == null || raw.isBlank()) return analysts;
            CrewAnalysts.analysts(mapper.readTree(raw)).forEach(node -> analysts.add(node.path(FIELD_NAME).asText("")));
        } catch (Exception e) {
            log.debug("Could not parse analyst names from resumes: {}", LogContent.reason(e));
        }
        return analysts;
    }

    /**
     * Publish triage_result to NATS for dashboard observability.
     */
    private void publishTriageResult(ThreadState state, List<TriageResult.SelectedAgent> agents,
                                      double overallConfidence, long inferenceMs,
                                      long inputTokens, long outputTokens) {
        try {
            var conn = natsProvider.getConnection();
            if (conn == null) return;

            var agentSummaries = new ArrayList<Map<String, Object>>();
            var agentNames = new ArrayList<String>();
            for (var agent : agents) {
                agentSummaries.add(Map.of(
                        FIELD_NAME, agent.name(),
                        FIELD_CONFIDENCE, agent.confidence(),
                        FIELD_REASON, agent.reason()
                ));
                agentNames.add(agent.name() + " (" + String.format("%.2f", agent.confidence()) + ")");
            }

            var metadata = new HashMap<String, Object>();
            metadata.put(FIELD_AGENTS, agentSummaries);
            metadata.put(FIELD_OVERALL_CONFIDENCE, overallConfidence);
            metadata.put(FIELD_INPUT_TOKENS, inputTokens);
            metadata.put(FIELD_OUTPUT_TOKENS, outputTokens);
            metadata.put(FIELD_INFERENCE_MS, inferenceMs);

            var content = "Selected " + agents.size() + " agents: " + String.join(", ", agentNames);

            var message = Map.of(
                    FIELD_MESSAGE_ID, UUID.randomUUID().toString(),
                    FIELD_THREAD_ID, state.threadId,
                    FIELD_AGENT_NAME, properties.agentName(),
                    FIELD_MESSAGE_TYPE, "triage_result",
                    FIELD_CONTENT, content,
                    FIELD_CHANNEL, CHANNEL_BROADCAST,
                    FIELD_TIMESTAMP, Instant.now().toString(),
                    FIELD_METADATA, metadata
            );

            String subject = broadcastSubject(state.crew, state.threadId);
            AgentTrace.publish(conn, subject, mapper.writeValueAsBytes(message));
            log.info("Published triage_result for thread {} ({})", state.threadId, LogContent.size(content));
            LogContent.debug(log, "Thread {} triage_result: {}", state.threadId, content);

        } catch (Exception e) {
            log.debug("Failed to publish triage_result: {}", LogContent.reason(e));
        }
    }

    /**
     * Classify channel from advisory technologies. Matches technology names against
     * configured channel names (from the Agent's discussChannels). Falls back to "general".
     * No hardcoded domain knowledge — channel names and technologies are both externalized.
     */
    String classifyChannelFromAdvisory(List<String> technologies) {
        if (technologies == null || technologies.isEmpty()) return CHANNEL_GENERAL;

        for (var tech : technologies) {
            var techLower = tech.toLowerCase();
            for (var channel : channels) {
                if (techLower.contains(channel) || channel.contains(techLower)) {
                    return channel;
                }
            }
        }
        return CHANNEL_GENERAL;
    }

    /** The user's question a thread_start message carries: metadata.userQuery, else its content. */
    static String extractUserQuery(JsonNode msg) {
        if (msg.has(FIELD_METADATA) && msg.get(FIELD_METADATA).has(FIELD_USER_QUERY)) {
            return msg.get(FIELD_METADATA).get(FIELD_USER_QUERY).asText();
        }
        return JsonFields.text(msg, FIELD_CONTENT);
    }

    private void cleanupOldThreads() {
        var evicted = new ArrayList<String>();
        threads.entrySet().removeIf(e -> {
            var state = e.getValue();
            long age = Duration.between(state.threadCreated, Instant.now()).getSeconds();
            if (state.phase == Phase.CLOSED && age > CLOSED_THREAD_EVICT_SECONDS) {
                evicted.add(state.threadId);
                return true;
            }
            // Final safety net for zombies older than 30 minutes - normally the
            // hard-ceiling watchdog closes active threads far sooner; this also reaps
            // abandoned PAUSED threads (which the watchdog deliberately exempts).
            if (state.phase != Phase.CLOSED && age > ZOMBIE_THREAD_EVICT_SECONDS) {
                return forceCloseZombie(state, age, evicted);
            }
            return false;
        });

        // Artifact GC Layer 1 (lifecycle-tied): a thread leaving memory means its
        // discussion is done, so prefix-delete its spilled artifacts from the object
        // store. Done at eviction (600s after close) rather than at closeThread so a
        // late consumer (e.g. the materializer sidecar still serving the compute
        // tooler) is never cut off mid-read. The bucket's 48h TTL is the backstop if
        // this misses; the orphan reaper (Layer 3) repairs leaks. Batch-delete lists
        // the bucket once for all threads evicted this pass.
        // Guard the connection here (not an early return) so a null connection still
        // lets the conversation-cache cleanup below run. deleteThreadArtifacts also
        // null-guards defensively.
        var conn = natsProvider.getConnection();
        if (!evicted.isEmpty() && conn != null) {
            DiscussionArtifacts.deleteThreadArtifacts(conn, natsProvider.scope(), evicted);
        }

        // Clean stale conversation cache entries (KV TTL handles durability eviction)
        conversationCache.entrySet().removeIf(e -> {
            var history = e.getValue();
            return Duration.between(history.lastAccessed, Instant.now()).toMinutes() > conversationTtlMinutes;
        });
    }

    /**
     * Force-close a zombie thread (non-CLOSED and older than
     * {@code ZOMBIE_THREAD_EVICT_SECONDS}) under the {@code transitioning} CAS so it
     * cannot race the 1s phase sweep or a thread_resume - the same CAS protocol the
     * watchdog follows. Records the eviction and returns {@code true} when the entry
     * should be removed from the thread map; {@code false} leaves it for a later pass
     * (a concurrent sweep owns it now). Extracted from {@link #cleanupOldThreads}'s
     * removeIf predicate to keep that method's cognitive complexity in bounds;
     * package-private so its three paths are unit-testable, like
     * {@link #forceCloseIfOverCeiling}.
     *
     * <p>Unlike {@link #forceCloseIfOverCeiling}, this issues the lighter
     * {@code publishThreadClose} + {@code completePending} directly instead of routing
     * through {@code closeThread}: a 30-minute zombie has nothing left to synthesize,
     * so the full close path would only add cost. This deliberate bypass is unchanged
     * from the inline form this method replaced.
     */
    boolean forceCloseZombie(ThreadState state, long age, List<String> evicted) {
        if (!state.transitioning.compareAndSet(false, true)) {
            return false; // a sweep owns it; revisit next pass
        }
        try {
            if (events.get().fenced(state)) {
                // Another coordinator owns the thread: close nothing, release the asker, drop the entry.
                completeFenced(state);
                evicted.add(state.threadId);
                return true;
            }
            if (state.phase == Phase.CLOSED) {
                // Another sweep already closed it. `return true` exits the caller's
                // removeIf predicate entirely, so the post-try evicted.add is NOT
                // reached - this is the single eviction record for this branch, not a
                // double-add.
                evicted.add(state.threadId);
                return true;
            }
            log.warn("Force-closing zombie thread {} (phase={}, age={}s)",
                    state.threadId, state.phase, age);
            String channel = state.primaryChannel != null ? state.primaryChannel : CHANNEL_GENERAL;
            publishThreadClose(state.threadId, channel);
            completePending(state.threadId, null);
            state.phase = Phase.CLOSED;
            closedThread(state, "zombie", channel);
            events.get().checkAtClose(state);
        } finally {
            state.transitioning.set(false);
        }
        evicted.add(state.threadId);
        return true;
    }

    /**
     * Reap orphaned artifacts (GC Layer 3): objects whose owning thread is no longer in
     * the live thread set and which are older than the grace window. {@code threads}
     * (this coordinator's in-memory map) is the authoritative liveness source - more
     * precise than any persisted KV, and the artifact key is thread-scoped so threadId
     * is exactly the segment the reaper checks. Crew-scoped inside reapOrphans.
     */
    private void reapOrphanArtifacts() {
        var conn = natsProvider.getConnection();
        if (conn == null) {
            return;
        }
        DiscussionArtifacts.reapOrphans(conn, natsProvider.scope(),
                threads::containsKey, ORPHAN_GRACE, Instant.now());
    }

    private static String truncate(String text, int maxLen) {
        if (text == null) return "";
        return text.length() > maxLen ? text.substring(0, maxLen) + "..." : text;
    }

    // --- RATIFY: the contributors check the draft before it is released ---

    /** The released answer's {@code metadata.ratification}, or nothing when no draft was put to the table. */
    private Map<String, Object> ratificationMetadata(ThreadState state) {
        return state.ratify.active() ? Map.of("ratification", state.ratify.metadata()) : Map.of();
    }

    /**
     * The metadata of the answer: how the table ratified it; for a stopped turn, that a person stopped it;
     * for an answer written because no agent could contribute, the infrastructure cause.
     */
    private Map<String, Object> synthesisMetadata(ThreadState state, String outcome) {
        if (OUTCOME_STOPPED.equals(outcome)) {
            return Map.of(FIELD_OUTCOME, OUTCOME_STOPPED);
        }
        boolean unanswered = CoordinatorWire.isUnanswered(outcome);
        // The cause the answer's text names, as decided when the text was written.
        boolean causeAnswer = unanswered || OUTCOME_FALLBACK.equals(outcome);
        FailureCause cause = causeAnswer ? state.failureCause : null;
        var metadata = new HashMap<String, Object>(cause != null
                ? Map.of(FIELD_FAILURE_CAUSE, cause.id()) : ratificationMetadata(state));
        if (unanswered) {
            metadata.put(FIELD_OUTCOME, CoordinatorWire.NO_ANSWER);
        }
        if (CoordinatorWire.NO_DATA.equals(outcome)) {
            metadata.put(FIELD_NO_DATA, true);
        }
        return metadata;
    }

    /**
     * Puts the synthesis to the table as a draft. False, and nothing done, when ratification is off
     * or no agent contributed (a direct answer): the caller releases the draft as the answer.
     */
    boolean beginRatification(ThreadState state, String draft, Instant synthesisStart) {
        if (!ratifyPolicy.enabled() || state.stopped) {
            return false;
        }
        var roster = ratifyRoster(state);
        if (roster.isEmpty()) {
            log.info("Thread {} - no contributor to ratify the draft; releasing it", state.threadId);
            return false;
        }
        state.ratify.begin(draft, roster, synthesisStart);
        state.ratify.naming(state.speakers());
        seedRatifyRoster(state, roster);
        state.phase = Phase.RATIFY;
        state.phaseStarted = Instant.now();
        enterPhase(state, "drafted");
        log.info("Thread {} - SYNTHESIZING -> RATIFY, draft to {}", state.threadId, roster);
        publishDraft(state);
        return true;
    }

    /** The agents asked to ratify: those whose evidence the draft rests on, and the whole crew when the archetype says so. */
    // Visible for testing
    Set<String> ratifyRoster(ThreadState state) {
        var roster = new java.util.TreeSet<String>();
        roster.addAll(state.agreeSignals.keySet());
        roster.addAll(state.concernSignals.keySet());
        roster.addAll(state.blockSignals.keySet());
        if (ratifyPolicy.roster() == RatifyPolicy.Roster.CREW) {
            roster.addAll(crewAgentNames());
        }
        roster.remove(properties.agentName());
        return roster;
    }

    /** The tooler and analyst names in the crew resumes. */
    private Set<String> crewAgentNames() {
        var names = new HashSet<String>();
        try {
            String raw = loadCrewResumes();
            if (raw == null || raw.isBlank()) {
                return names;
            }
            for (JsonNode node : mapper.readTree(raw)) {
                String role = node.path("role").asText("");
                if (ROLE_TOOLER.equalsIgnoreCase(role) || ROLE_ANALYST.equalsIgnoreCase(role)) {
                    names.add(node.path(FIELD_NAME).asText(""));
                }
            }
        } catch (Exception e) {
            log.debug("Could not read the crew's agent names from the resumes: {}", LogContent.reason(e));
        }
        names.remove("");
        return names;
    }

    /** Every ratifier is pending from the moment the draft is published, with the deadline a triaging signal opens. */
    private void seedRatifyRoster(ThreadState state, Collection<String> roster) {
        // Nothing is pending when a round begins (the round ended because every ratifier had answered),
        // so clearing and filling is not racing the deadline check.
        state.pendingEvaluations.clear();
        state.phaseRoster.set(PhaseRoster.of(roster));
        long deadline = System.currentTimeMillis() + properties.triageModel().timeoutSeconds() * 1000L;
        for (String agent : roster) {
            state.pendingEvaluations.put(agent, deadline);
        }
        metrics.setPendingEvaluations(state.pendingEvaluations.size());
    }

    /** Publishes the draft of the current round on the broadcast subject; only the roster acts on it. */
    private void publishDraft(ThreadState state) {
        try {
            var conn = natsProvider.getConnection();
            if (conn == null) return;
            var roster = new ArrayList<>(new java.util.TreeSet<>(state.ratify.roster()));
            var metadata = new HashMap<String, Object>();
            metadata.put(FIELD_USER_QUERY, state.userQuery);
            metadata.put("draftId", state.ratify.draftId());
            metadata.put("round", state.ratify.round());
            metadata.put("maxRounds", ratifyPolicy.maxRounds());
            metadata.put("roster", roster);
            metadata.put(FIELD_INNER_CIRCLE, roster);
            if (state.ratify.round() > 1) {
                metadata.put("objections", state.ratify.answeredObjections());
            }
            var message = Map.of(
                    FIELD_MESSAGE_ID, UUID.randomUUID().toString(),
                    FIELD_THREAD_ID, state.threadId,
                    FIELD_AGENT_NAME, properties.agentName(),
                    FIELD_MESSAGE_TYPE, RatifyText.MSG_DRAFT,
                    FIELD_CONTENT, publishedContent(MSG_SYNTHESIS, state.ratify.draft()),
                    FIELD_CHANNEL, CHANNEL_BROADCAST,
                    FIELD_TIMESTAMP, Instant.now().toString(),
                    FIELD_METADATA, metadata);
            AgentTrace.publish(conn, broadcastSubject(state.crew, state.threadId), mapper.writeValueAsBytes(message));
            log.info("Published draft round {} of thread {} to {}", state.ratify.round(), state.threadId, roster);
        } catch (Exception e) {
            log.warn("Failed to publish the draft of thread {}: {}", state.threadId, LogContent.reason(e));
        }
    }

    /** True for the draft, the replies to it, and any terminal signal that arrives while the thread is in RATIFY. */
    private static boolean isRatifyTraffic(ThreadState state, JsonNode msg, String messageType) {
        return RatifyText.MSG_DRAFT.equals(messageType)
                || msg.path(FIELD_METADATA).has(RatifyText.FIELD_RATIFIES)
                || (state.phase == Phase.RATIFY && TurnSignals.endsPhaseTurn(messageType, msg));
    }

    /**
     * Counts a reply to the current round. Everything else is dropped: the coordinator's own draft,
     * a reply that comes after the phase, a reply to an earlier round, and a late signal of the evidence phases.
     */
    // Visible for testing
    void applyRatifyTraffic(ThreadState state, String agentName, String messageType, String content, JsonNode msg) {
        if (properties.agentName().equals(agentName) || state.phase != Phase.RATIFY) {
            return;
        }
        var kind = RatifyReply.Kind.ofSignal(messageType);
        int round = msg.path(FIELD_METADATA).path(RatifyText.FIELD_RATIFIES).asInt(0);
        String draftId = msg.path(FIELD_METADATA).path(RatifyText.FIELD_DRAFT_ID).asText("");
        if (kind == null || round == 0 || !state.ratify.recordReply(agentName, kind, content, round, draftId)) {
            return;
        }
        state.pendingEvaluations.remove(agentName);
        state.phaseRoster.get().recordTerminalSignal(agentName);
        state.lastSignalReceived = Instant.now();
        metrics.setPendingEvaluations(state.pendingEvaluations.size());
        log.info("Thread {} - {} answered round {} of the draft: {}", state.threadId, agentName, round, kind.signal());
    }

    /** RATIFY's phase rule: the moment every ratifier has answered or missed its deadline, close or revise. */
    // Visible for testing
    void settleRatify(ThreadState state) {
        checkRatifyTimeouts(state);
        if (!state.ratify.everyoneAnswered()) {
            return;
        }
        events.get().settled(state, "roster_signalled");
        if (state.ratify.objections().isEmpty() || !ratifyPolicy.allowsRevisionAfter(state.ratify.round())) {
            releaseRatification(state, state.ratify.outcome());
        } else if (state.ratify.beginRevision()) {
            startRevision(state);
        }
    }

    /** Queues the revision; a coordinator that cannot queue it releases the draft with the objections. */
    private void startRevision(ThreadState state) {
        try {
            submitLlm(() -> reviseDraft(state));
        } catch (RuntimeException e) {
            log.warn("Thread {} - the revision could not be queued ({}); releasing the draft with the objections",
                    state.threadId, LogContent.reason(e));
            state.ratify.abandonRevision();
            releaseRatification(state, "revision_failed");
        }
    }

    /** A ratifier past its deadline did not answer: a failure the table sees, never an agreement. */
    private void checkRatifyTimeouts(ThreadState state) {
        long now = System.currentTimeMillis();
        state.pendingEvaluations.entrySet().removeIf(entry -> {
            if (entry.getValue() >= now) {
                return false;
            }
            String agent = entry.getKey();
            int round = state.ratify.round();
            log.warn("Thread {} - {} did not ratify round {} within its deadline", state.threadId, agent, round);
            state.ratify.recordReply(agent, RatifyReply.Kind.FAILURE, "did not answer within the deadline", round,
                    state.ratify.draftId());
            state.phaseRoster.get().recordTerminalSignal(agent);
            publishSyntheticFailure(agent, state.threadId,
                    state.primaryChannel != null ? state.primaryChannel : CHANNEL_GENERAL,
                    Map.of(RatifyText.FIELD_RATIFIES, round, RatifyText.FIELD_DRAFT_ID, state.ratify.draftId()));
            return true;
        });
        metrics.setPendingEvaluations(state.pendingEvaluations.size());
    }

    /**
     * The coordinator revises the draft once, with the objections in front of it, and puts the
     * revision to the same roster. A revision that cannot be written leaves the draft as it is and
     * releases it with the objections: the table's objection is never dropped.
     */
    private void reviseDraft(ThreadState state) {
        try {
            String prompt = RatifyText.revisionPrompt(state.synthesisInput, state.ratify.draft(),
                    state.ratify.objections());
            var result = chatService.simpleLlmCallWithTokens(systemPromptFor(state), prompt);
            recordPlacedCall(state, PHASE_SYNTHESIS, result);
            state.addSynthesisTokens(result.inputTokens(), result.outputTokens());
            if (state.phase != Phase.RATIFY) {
                return;
            }
            String revised = publishable(result.text(), state);
            if (revised.isEmpty()) {
                throw new IllegalStateException("the revision came back empty");
            }
            if (!state.ratify.revise(revised)) {
                return; // released meanwhile: nothing more goes on the table
            }
            seedRatifyRoster(state, state.ratify.roster());
            state.phaseStarted = Instant.now();
            log.info("Thread {} - revised the draft on {} objection(s); round {}", state.threadId,
                    state.ratify.answeredObjections().size(), state.ratify.round());
            publishDraft(state);
        } catch (Exception e) {
            log.warn("Thread {} - the revision failed ({}); releasing the draft with the objections",
                    state.threadId, LogContent.reason(e));
            state.ratify.abandonRevision();
            releaseRatification(state, "revision_failed");
        }
    }

    /**
     * Releases the draft as the answer: when the roster ratified, as it is; otherwise with the
     * objections that stand and the agents that did not answer, in the text and in the metadata.
     * Once: a stop request and the phase rule cannot both release.
     */
    void releaseRatification(ThreadState state, String reason) {
        if (state.phase != Phase.RATIFY || !state.ratify.claimRelease()) {
            return;
        }
        log.info("Thread {} - RATIFY -> CLOSED ({}, round {})", state.threadId, reason, state.ratify.round());
        completeSynthesisPhase(state, resolveChannel(state), state.ratify.releaseText(),
                state.ratify.startedAt(), "synthesized");
    }

    /** A ratified draft or findings close at the ceiling; anything else closes as not answered. */
    private String ceilingOutcome(ThreadState state) {
        return state.phase == Phase.RATIFY && state.ratify.active() ? OUTCOME_CEILING : answeredAs(state, OUTCOME_CEILING);
    }

    /** The answer of a thread that overran the hard ceiling: the draft with its objections while in RATIFY. */
    private String ceilingAnswer(ThreadState state) {
        String answer = state.phase == Phase.RATIFY && state.ratify.active()
                ? state.ratify.releaseText() : buildFallbackResponse(state);
        return answer + notReadNotice(state);
    }

    /**
     * What follows an answer written without a synthesis that saw what was unread: how many stored results
     * nobody read and how large they are, naming no agent or tool. Empty when everything was read.
     */
    private String notReadNotice(ThreadState state) {
        var groups = unreadGroups(state);
        if (groups.isEmpty()) {
            return "";
        }
        return "\n\n" + PromptFiles.render(BLOCKS_FILE, "not-read-notice", Map.of(
                "count", Integer.toString(groups.stream().mapToInt(UnreadResults.Unread::count).sum()),
                "bytes", Long.toString(groups.stream().mapToLong(UnreadResults.Unread::bytes).sum())));
    }

    /**
     * What the hard ceiling allows a question that has a reading round: the decision call, then
     * {@value #QUEUED_READING_TURNS} turns' waits to start and to answer one after another. A safety net sized
     * for the serial case: tasks sent together still queue for the model on a single accelerator.
     */
    long readingBudgetSeconds() {
        return synthesisTimeoutSeconds + (long) QUEUED_READING_TURNS
                * (properties.triageModel().timeoutSeconds() + evaluationTimeoutSeconds);
    }

    /** What the hard ceiling allows for ratification: every round's wait for the roster and, for a revision, the call. */
    private long ratifyBudgetSeconds() {
        return ratifyPolicy.enabled()
                ? (long) ratifyPolicy.maxRounds() * (properties.triageModel().timeoutSeconds() + synthesisTimeoutSeconds)
                : 0;
    }

    // Phase state machine
    enum Phase {
        SUBMITTED,      // Initial state
        ADVISORY,       // Generating advisory inline via LLM (~3s)
        EVALUATING,     // Toolers gather; settles when every selected tooler has signalled
        REVIEW,         // Analysts cross-check (skipped for single tooler agree); settles when every woken analyst has signalled
        PAUSED,         // External pause — settle timer suspended, no phase transitions
        SYNTHESIZING,   // LLM synthesizing the draft answer
        RATIFY,         // The contributors check the draft; the coordinator revises once on objections; settles when the roster has answered
        CLOSED          // Thread complete
    }

    /**
     * One message of the thread as the coordinator holds it. {@code replaced} marks an agent's
     * finding that a later recheck replaced: the synthesis is told it was replaced, not its text.
     */
    record MessageRecord(String agentName, String messageType, String content,
                                  String channel, Instant timestamp, boolean replaced, JsonNode evidence,
                                  List<UnreadResult> unread, String loneStatement) {
        MessageRecord(String agentName, String messageType, String content, String channel, Instant timestamp) {
            this(agentName, messageType, content, channel, timestamp, false, null, List.of());
        }

        /** A message whose sender listed no unread result. */
        @SuppressWarnings("java:S107") // the record's own fields
        MessageRecord(String agentName, String messageType, String content, String channel, Instant timestamp,
                      boolean replaced, JsonNode evidence) {
            this(agentName, messageType, content, channel, timestamp, replaced, evidence, List.of());
        }

        /** A message whose metadata named no lone statement. */
        @SuppressWarnings("java:S107") // the record's own fields
        MessageRecord(String agentName, String messageType, String content, String channel, Instant timestamp,
                      boolean replaced, JsonNode evidence, List<UnreadResult> unread) {
            this(agentName, messageType, content, channel, timestamp, replaced, evidence, unread, "");
        }

        /** The content as findings are judged: without the statement that was only the sender's verdict. */
        String findingText() {
            boolean leads = !loneStatement.isEmpty() && content.startsWith(loneStatement);
            return leads ? content.substring(loneStatement.length()).stripLeading() : content;
        }

        MessageRecord asReplaced() {
            return new MessageRecord(agentName, messageType, content, channel, timestamp, true, evidence, unread,
                    loneStatement);
        }
    }

    /**
     * Broadcast subject for a thread of {@code crew} in this agent's namespace:
     * kubemoot.discuss.{ns}.{crew}.broadcast.{threadId} (crew token omitted when null/empty).
     */
    private String broadcastSubject(String crew, String threadId) {
        return natsProvider.scope().forCrew(crew).broadcastSubject(threadId);
    }

    /**
     * Channel subject for a thread of {@code crew} in this agent's namespace:
     * kubemoot.discuss.{ns}.{crew}.{channel}.{threadId} (crew token omitted when null/empty).
     */
    private String channelSubject(String crew, String channel, String threadId) {
        return natsProvider.scope().forCrew(crew).discussSubject(channel, threadId);
    }

    /** Runs a coordinator model call on the executor made for them, counting it while it is queued or running. */
    void submitLlm(Runnable task) {
        llmInFlight.incrementAndGet();
        try {
            llmExecutor.submit(Context.current().wrap(() -> {
                try {
                    task.run();
                } finally {
                    llmInFlight.decrementAndGet();
                }
            }));
        } catch (RuntimeException e) {
            llmInFlight.decrementAndGet();
            throw e;
        }
    }

    /** Stops the model-call executor, so a test can see a submit refused. */
    void stopLlmExecutor() {
        llmExecutor.shutdownNow();
    }

    /** How many model calls the coordinator has queued or running; zero means its background work is done. For tests. */
    int llmTasksInFlight() {
        return llmInFlight.get();
    }

    // --- what a restarted coordinator asks of the orchestrator (see CoordinatorResume) ---

    /** The agent name this coordinator publishes under. */
    String coordinatorName() {
        return properties.agentName();
    }

    /** Puts a thread rebuilt from its log in the map the phase sweep walks. */
    void registerResumed(ThreadState state) {
        threads.put(state.threadId, state);
        metrics.threadStarted();
    }

    /** True when this replica has the thread in memory, open or closed. */
    boolean holdsThread(String threadId) {
        return threads.containsKey(threadId);
    }

    /** The thread in memory that the request at {@code requestSeq} started, or null. */
    ThreadState threadForRequest(long requestSeq) {
        return threads.values().stream().filter(t -> t.requestSeq == requestSeq).findFirst().orElse(null);
    }

    /**
     * Gives every agent still pending a fresh window: the time the thread had no coordinator
     * is not charged to the agents. The window is what a heartbeat gives (the agent's expected
     * time, at least one heartbeat, plus grace), or what the logged deadline still had left at
     * the last event when that is longer (a triaging agent queued for an accelerator).
     */
    void rearmDeadlines(ThreadState state, Map<String, Long> logged, long lastEventAtMs, long nowMs) {
        logged.forEach((agent, deadline) -> {
            String server = lastServerByAgent.getOrDefault(agent, UNKNOWN_SERVER);
            long window = deadlineWindowMs(latencyTracker.getExpectedSeconds(agent, server), evalGraceMs);
            state.pendingEvaluations.put(agent, nowMs + Math.max(window, deadline - lastEventAtMs));
        });
        metrics.setPendingEvaluations(state.pendingEvaluations.size());
    }

    /** Runs the advisory step again, on the executor the first run used. */
    void rerunAdvisory(ThreadState state) {
        submitLlm(() -> runAdvisoryGeneration(state));
    }

    /**
     * The analysts a restarted coordinator wakes again: the review roster the log restored, so the
     * analysts it waits for are the ones woken. Without a restored roster of analysts, the plan is
     * made again from the thread.
     */
    List<String> resumedReviewCircle(ThreadState state) {
        var analysts = analystNamesFromResumes();
        var roster = new ArrayList<String>(state.phaseRoster.get().members());
        roster.retainAll(analysts);
        if (!roster.isEmpty()) {
            return roster.stream().sorted().toList();
        }
        return reviewPlan(state, analysts).circle();
    }

    /** Which analysts review (see {@link ReviewConvening}); an empty circle means every analyst. */
    ReviewConvening.Plan reviewPlan(ThreadState state, Set<String> analysts) {
        var selected = analystCircleFrom(state.innerCircle, analysts);
        try {
            String raw = loadCrewResumes();
            JsonNode resumes = raw == null || raw.isBlank() ? null : mapper.readTree(raw);
            var gatherers = ReviewConvening.gatherers(state.agreeSignals.keySet(), state.concernSignals.keySet(),
                    state.innerCircle, analysts);
            var texts = new ArrayList<String>(state.agreeSignals.values());
            texts.addAll(state.concernSignals.values());
            texts.addAll(state.blockSignals.values());
            var findings = new ReviewConvening.Findings(ReviewConvening.hasCalculation(resumes, gatherers, texts),
                    !state.settlesWithoutReview());
            return ReviewConvening.plan(reviewPolicy, resumes, state.advisoryTechnologies, gatherers,
                    selected, state.userQuery, findings);
        } catch (com.fasterxml.jackson.core.JsonProcessingException e) {
            log.warn("Thread {} - review convening could not read the crew resumes ({}); using the coordinator's selection",
                    state.threadId, e.getMessage());
            return new ReviewConvening.Plan(selected, selected.isEmpty()
                    ? ReviewConvening.BASIS_ALL : ReviewConvening.BASIS_SELECTED);
        }
    }

    /** True when no analyst is relevant to the answer (see {@link ReviewConvening#BASIS_NONE}). */
    static boolean nobodyRelevant(ReviewConvening.Plan plan) {
        return ReviewConvening.BASIS_NONE.equals(plan.basis());
    }

    // Visible for testing
    static class ThreadState {
        final String threadId;
        Instant threadCreated = Instant.now(); // not final: tests age a thread past the ceiling
        /** When the reply that reopened the thread arrived; null until one does. */
        Instant reopenedAt;

        /** Where the hard ceiling counts from: the question being answered now. */
        Instant questionStarted() {
            return reopenedAt == null ? threadCreated : reopenedAt;
        }
        final List<MessageRecord> messages = new CopyOnWriteArrayList<>();

        /** The agents and message types of this thread: whose labels its answer can hold. */
        ThreadLabels.Speakers speakers() {
            var agents = new java.util.HashSet<String>();
            var types = new java.util.HashSet<String>();
            messages.forEach(m -> {
                agents.add(m.agentName());
                types.add(m.messageType());
            });
            agents.addAll(agreeSignals.keySet());
            agents.addAll(concernSignals.keySet());
            agents.addAll(blockSignals.keySet());
            agents.addAll(standAsideSignals);
            agents.addAll(failureSignals.keySet());
            return new ThreadLabels.Speakers(agents, types);
        }
        /** What the thread cost and how it went, published on thread_close. */
        final DiscussionReceipt receipt = new DiscussionReceipt(threadCreated);
        final Set<String> seenMessageIds = ConcurrentHashMap.newKeySet();
        /** What the coordinator log needs to name this thread's events. */
        final CoordinatorTrace trace = new CoordinatorTrace();

        // Phase tracking
        volatile Phase phase = Phase.SUBMITTED;
        volatile Instant phaseStarted = Instant.now();
        // Saved phase across PAUSED — restored on thread_resume.
        volatile Phase phaseBeforePause;
        // True once a person stopped the turn: the thread is closed with the stopped text, and no
        // synthesis, draft or fallback that is still running may close it again.
        volatile boolean stopped;
        final AtomicBoolean transitioning = new AtomicBoolean(false);
        // True while a phase check of this thread is queued or running on the llmExecutor.
        final AtomicBoolean checkQueued = new AtomicBoolean(false);
        // The one outage wait of the close in progress, shared by its log events and its publishes,
        // so a close waits out a NATS restart at most once. Null while the thread is open.
        final AtomicReference<OutageBackoff.Wait> closeWait = new AtomicReference<>();
        // True while the advisory LLM call is running asynchronously.
        // Evaluation phase must not transition while advisory is pending —
        // agents won't respond until advisory_ready is published.
        final AtomicBoolean advisoryPending = new AtomicBoolean(false);
        // True once the ADVISORY edge has been dispatched, so the checker's later ticks do not repeat it.
        // Not persisted: a restarted coordinator dispatches the edge again from the log's ADVISORY position.
        final AtomicBoolean advisoryDispatched = new AtomicBoolean(false);
        // The participants the current phase waits for; replaced whole when a phase begins.
        final AtomicReference<PhaseRoster> phaseRoster = new AtomicReference<>(PhaseRoster.unknown());

        // Thread metadata
        volatile String userQuery;
        volatile String primaryChannel;
        volatile String conversationId;
        volatile String crew;
        /**
         * Who is asking: the requester, with the date fixed when the question arrived (null for an
         * older request), and the principal that asked, for the turn context when the crew exposes
         * the caller (null when none). Replaced whole, so the two are always read together.
         */
        final AtomicReference<Asker> asker = new AtomicReference<>(new Asker(null, null));
        /** The stream sequence of the request that started the thread; 0 for a thread no request started. */
        volatile long requestSeq;
        /**
         * The highest discussion stream sequence applied for the thread. Every event the
         * coordinator writes carries it, so a coordinator that takes the thread over knows which
         * stop, pause and resume messages the decisions already account for. 0 when the live
         * feed does not carry sequences.
         */
        volatile long discussSeq;
        private static final AtomicLongFieldUpdater<ThreadState> DISCUSS_SEQ =
                AtomicLongFieldUpdater.newUpdater(ThreadState.class, "discussSeq");
        private static final AtomicLongFieldUpdater<ThreadState> SYNTHESIS_IN =
                AtomicLongFieldUpdater.newUpdater(ThreadState.class, "synthesisInputTokens");
        private static final AtomicLongFieldUpdater<ThreadState> SYNTHESIS_OUT =
                AtomicLongFieldUpdater.newUpdater(ThreadState.class, "synthesisOutputTokens");
        private static final AtomicLongFieldUpdater<ThreadState> SELECTION_IN =
                AtomicLongFieldUpdater.newUpdater(ThreadState.class, "triageInputTokens");
        private static final AtomicLongFieldUpdater<ThreadState> SELECTION_OUT =
                AtomicLongFieldUpdater.newUpdater(ThreadState.class, "triageOutputTokens");

        /** Raises the highest applied stream sequence; a lower one changes nothing. Safe across threads. */
        void raiseDiscussSeq(long streamSequence) {
            DISCUSS_SEQ.accumulateAndGet(this, streamSequence, Math::max);
        }

        /** Adds a later selection decision's tokens to the thread's selection totals. Safe across threads. */
        void addSelectionTokens(long input, long output) {
            SELECTION_IN.addAndGet(this, input);
            SELECTION_OUT.addAndGet(this, output);
        }

        /** Adds a synthesis call's tokens to the thread's totals. Safe across threads. */
        void addSynthesisTokens(long input, long output) {
            SYNTHESIS_IN.addAndGet(this, input);
            SYNTHESIS_OUT.addAndGet(this, output);
        }
        /** The answer, once the thread has closed with one. */
        volatile String answer;
        /** The infrastructure cause the answer names when no agent could contribute; null when it names none. */
        volatile FailureCause failureCause;

        // Advisory tracking
        volatile String advisoryContent;
        /** What the coordinator asked of each convened member; none when it gave no per-member tasks. */
        final AtomicReference<MemberTasks> memberTasks = new AtomicReference<>(MemberTasks.NONE);
        List<String> advisoryTechnologies = new CopyOnWriteArrayList<>();
        // Tracks when the last agent signal arrived (for settle-window early transitions)
        volatile Instant lastSignalReceived;

        // Signal tracking (agent name → content)
        final ConcurrentHashMap<String, String> agreeSignals = new ConcurrentHashMap<>();
        final ConcurrentHashMap<String, String> concernSignals = new ConcurrentHashMap<>();
        final ConcurrentHashMap<String, String> blockSignals = new ConcurrentHashMap<>();
        final Set<String> standAsideSignals = ConcurrentHashMap.newKeySet();
        /**
         * Agents that published a `failure` signal — tried to evaluate but
         * couldn't complete due to infrastructure failure (MCP tool timeout,
         * model OOM, exhausted tool iterations). Tracked SEPARATELY from
         * standAsideSignals because the semantics differ: stand_aside means
         * "I chose not to weigh in" (typically followed by a real text
         * response or NOTHING_TO_ADD), failure means "I tried but
         * couldn't" (typically due to broken tools/MCP/model). Both count
         * as "done" for settle math (the coordinator doesn't wait), but
         * gap detection treats them differently: many stand-asides + zero
         * agrees suggests a tooler gap (no relevant expertise);
         * many failures + zero agrees suggests an infrastructure gap (the
         * MCP servers or model servers need attention, not new toolers).
         */
        final ConcurrentHashMap<String, String> failureSignals = new ConcurrentHashMap<>();
        /** The failureType each failed agent published, by agent; absent after a restart. */
        final ConcurrentHashMap<String, String> failureTypes = new ConcurrentHashMap<>();
        /** The last tool error each failed agent published (empty when it had none), by agent; absent after a restart. */
        final ConcurrentHashMap<String, String> failureErrors = new ConcurrentHashMap<>();
        /** Names of the tools failure signals reported missing or failing: what a user can be told. */
        final java.util.Set<String> failedSources = ConcurrentHashMap.newKeySet();
        /** Agents that stood aside for accelerator capacity: agent name to accelerator-busy or model-too-large. */
        final ConcurrentHashMap<String, String> capacityStandAsides = new ConcurrentHashMap<>();
        /** Models a model-too-large stand-aside named. */
        final Set<String> tooLargeModels = ConcurrentHashMap.newKeySet();
        /** The coordinator's own synthesis prompt was larger than every GPU's context window. */
        volatile boolean synthesisPromptTooLarge;
        /** Agents currently waiting for GPU capacity: agent name to the model they wait for. */
        final ConcurrentHashMap<String, String> waitingAgents = new ConcurrentHashMap<>();

        void clearCapacitySignals() {
            capacityStandAsides.clear();
            tooLargeModels.clear();
            waitingAgents.clear();
        }
        // Agents with role=researcher (e.g., internet search) — excluded from
        // settle triggers, single-agree skip, and gap detection so toolers get full
        // evaluation time and gaps still fire when only researchers answer.
        final Set<String> researcherAgents = ConcurrentHashMap.newKeySet();

        // Token tracking for coordinator LLM calls
        volatile long advisoryInputTokens;
        volatile long advisoryOutputTokens;
        // Where the advisory call ran; null until it has.
        final AtomicReference<ModelUse> advisoryModelUse = new AtomicReference<>();
        volatile long triageInputTokens;
        volatile long triageOutputTokens;
        volatile long synthesisInputTokens;
        volatile long synthesisOutputTokens;
        // Triage subcommittee — set of agent names selected by triage LLM call.
        // When non-null and non-empty, only these agents should evaluate.
        // volatile: assigned on llmExecutor threads, read on the phase-transition
        // checker thread (advisory_ready and review_ready publishes).
        volatile Set<String> innerCircle; // NOSONAR S3077: volatile reference + only ever assigned ConcurrentHashMap.newKeySet(); thread-safe by construction (ref visibility + concurrent contents)
        volatile double triageConfidence = -1.0;
        // Skills selected by the coordinator for this discussion. Set when the
        // coordinator's reasoning JSON includes a "skills" array. Empty set means
        // no skills were selected (behavior unchanged from pre-skills baseline).
        // volatile: written on llmExecutor thread, read on phase-transition thread.
        volatile Set<String> selectedSkills; // NOSONAR S3077: same pattern as innerCircle
        /** The draft on the table and what the roster answered (see RatifyState); inactive before RATIFY. */
        final RatifyState ratify = new RatifyState();
        /** The turn's clarifying questions (see RecheckState). */
        final RecheckState recheck = new RecheckState();
        /** When the current reading round began; null when this process did not begin it. */
        volatile Stopwatch readingClock;
        /** What the reading round of one question came to, published on the thread's close. */
        volatile ReadingReport.Counts readingCounts;
        /** The thread's reading round; it outlives a reopen, since a thread has one reading decision. */
        final ReadState readings = new ReadState();
        /** The question's one second brief: what was asked and who reported. */
        final SecondBriefState secondBrief = new SecondBriefState();

        /** True while a clarifying question or a reading round waits for an agent. */
        boolean holdsForTurns() {
            return recheck.inProgress() || readings.inProgress();
        }

        /** True once a call to another crew brought an answer. */
        boolean peerAnswered;
        /** The calls this thread made to other crews that have no outcome yet; they hold the thread open. */
        final PeerCallHold peerCalls = new PeerCallHold();
        /** Declared kinds outside the runtime's table that agents signalled: agent to "kind: content". */
        final ConcurrentHashMap<String, String> declaredSignals = new ConcurrentHashMap<>();
        /** The text the synthesis call answered from, kept for the revision when the table objects. */
        volatile String synthesisInput = "";
        /** Why these analysts were convened for review (see ReviewConvening); null before review. */
        volatile String reviewBasis;
        /** Why review.when skipped the review (review_off or no_disagreement); null otherwise. */
        volatile String reviewSkipped;

        /** True when at least one agent agreed and none raised a concern, a block or a failure. */
        boolean settlesWithoutReview() {
            return !agreeSignals.isEmpty() && concernSignals.isEmpty() && blockSignals.isEmpty()
                    && failureSignals.isEmpty();
        }
        /** The analysts convened once the first review pass has replied (see ReviewConvening.Order); empty when none. */
        final AtomicReference<List<String>> reviewSecondPass = new AtomicReference<>(List.of());
        /** The analysts of the review pass before this one, whose blocks, stand-asides and failures the second pass is shown. */
        final AtomicReference<List<String>> reviewFirstPass = new AtomicReference<>(List.of());

        // Agents that have published an evaluating signal but not yet a terminal signal.
        // Map: agentName → deadline epoch ms (P90 + grace). The settle timer must not fire
        // while any non-expired entry exists here.
        final ConcurrentHashMap<String, Long> pendingEvaluations = new ConcurrentHashMap<>();

        /**
         * The one step that takes the thread out of ADVISORY: true, with the phase moved to {@code next}, only
         * when the thread is still ADVISORY and no stop or close is under way; false leaves it untouched.
         */
        synchronized boolean claimAdvisory(Phase next) {
            if (phase != Phase.ADVISORY || stopped || closeWait.get() != null) {
                return false;
            }
            phase = next;
            phaseStarted = Instant.now();
            return true;
        }

        /**
         * The one step that takes the thread from SYNTHESIZING back to EVALUATING: refused, with nothing
         * changed, when the thread left that phase, was stopped or is closing. {@code prepare} sets what
         * the gathering waits for and may refuse; the phase shows only after it, so a sweep that sees
         * EVALUATING sees the whole roster.
         */
        synchronized boolean claimSecondGathering(java.util.function.BooleanSupplier prepare) {
            if (phase != Phase.SYNTHESIZING || stopped || closeWait.get() != null || !prepare.getAsBoolean()) {
                return false;
            }
            phaseStarted = Instant.now();
            phase = Phase.EVALUATING;
            return true;
        }

        /**
         * Pauses the thread: the check and the phase write are one step under the thread's lock, the monitor
         * {@link #claimAdvisory} takes, so a pause cannot save a phase another step has just left. Returns the
         * phase it saved, or null when a pause is not honored from the current phase.
         */
        synchronized Phase pause() {
            if (!canPause(phase)) {
                return null;
            }
            phaseBeforePause = phase;
            phase = Phase.PAUSED;
            return phaseBeforePause;
        }

        /** Resumes a paused thread under the same lock; returns the restored phase, or null when it was not paused. */
        synchronized Phase resume() {
            Phase restored = resumeTarget(phase, phaseBeforePause);
            if (restored == null) {
                return null;
            }
            phase = restored;
            phaseStarted = Instant.now();
            phaseBeforePause = null;
            return restored;
        }

        /**
         * Marks the thread stopped unless a stop or a close is already under way or the phase no
         * longer allows one; true when this caller stopped it.
         */
        synchronized boolean markStopped() {
            // A close already under way is the answer: a stop that comes after it changes nothing.
            if (!canStop(phase) || stopped || closeWait.get() != null) {
                return false;
            }
            stopped = true;
            return true;
        }

        /** Starts the close's outage wait unless the thread already has one; true when this caller started it. */
        synchronized boolean startCloseWait(Supplier<OutageBackoff.Wait> start) {
            if (closeWait.get() != null) {
                return false;
            }
            closeWait.set(start.get());
            return true;
        }

        ThreadState(String threadId) {
            this.threadId = threadId;
        }
    }

    // --- Conversation history for cross-thread context (NATS KV-backed) ---

    record ConversationTurn(String query, String response, String threadId, String timestamp) {}

    static class ConversationHistory {
        List<ConversationTurn> turns = new ArrayList<>();
        volatile Instant lastAccessed = Instant.now();

        // Jackson needs these
        public List<ConversationTurn> getTurns() { return turns; }
        public void setTurns(List<ConversationTurn> turns) { this.turns = turns; }

        void addTurn(ConversationTurn turn, int maxTurns) {
            turns.add(turn);
            lastAccessed = Instant.now();
            while (turns.size() > maxTurns) {
                turns.removeFirst();
            }
        }

        void touch() {
            lastAccessed = Instant.now();
        }
    }

    /**
     * Adds the turn to the conversation. A request a restarted coordinator was handed again
     * ({@code once}) may already have its turn from before the restart, so the turn is added
     * only when none of the conversation's turns came from this thread.
     */
    void recordConversationTurn(String conversationId, String query, String response, String threadId,
                                        boolean once) {
        if (!CrewScope.validConversationId(conversationId)) {
            log.debug("Not recording a turn: the conversation id is not a valid id");
            return;
        }
        var history = loadConversationHistory(conversationId);
        if (once && history.turns.stream().anyMatch(turn -> threadId.equals(turn.threadId()))) {
            return;
        }
        history.addTurn(new ConversationTurn(query, response, threadId, Instant.now().toString()), maxConversationTurns);
        conversationCache.put(conversationId, history);
        persistConversationHistory(conversationId, history);
        log.info("Recorded conversation turn for {} (now {} turns)", truncate(conversationId, LOG_ID_PREVIEW_CHARS), history.turns.size());
    }

    /**
     * Build conversation context as a list of Q&A maps for serialization into NATS messages.
     * Returns empty list if no prior turns exist.
     */
    List<Map<String, String>> buildConversationContext(String conversationId) {
        if (conversationId == null) return List.of();
        if (!CrewScope.validConversationId(conversationId)) {
            log.debug("No conversation history: the conversation id is not a valid id");
            return List.of();
        }
        var history = loadConversationHistory(conversationId);
        if (history.turns.isEmpty()) return List.of();

        history.touch();
        var context = new ArrayList<Map<String, String>>();
        for (var turn : history.turns) {
            context.add(Map.of(
                    FIELD_QUERY, turn.query,
                    FIELD_RESPONSE, truncate(turn.response, PERSISTED_RESPONSE_CHARS)
            ));
        }
        return context;
    }

    /**
     * Load conversation history: check in-memory cache first, then NATS KV.
     * Returns empty history if nothing found (never null).
     */
    private ConversationHistory loadConversationHistory(String conversationId) {
        // Check in-memory cache first
        var cached = conversationCache.get(conversationId);
        if (cached != null) {
            cached.touch();
            return cached;
        }

        // Try NATS KV
        try {
            var conn = natsProvider.getConnection();
            if (conn != null) {
                var kv = conn.keyValue(natsProvider.scope().conversationsBucket());
                var entry = readConversationEntry(kv, conversationId);
                if (entry != null && entry.getValue() != null) {
                    var history = deserializeHistory(entry.getValue());
                    history.lastAccessed = Instant.now();
                    conversationCache.put(conversationId, history);
                    log.info("Restored conversation {} from NATS KV ({} turns)",
                            truncate(conversationId, LOG_ID_PREVIEW_CHARS), history.turns.size());
                    return history;
                }
            }
        } catch (Exception e) {
            log.debug("Could not load conversation {} from KV: {}", truncate(conversationId, LOG_ID_PREVIEW_CHARS), LogContent.reason(e));
        }

        // Nothing found — return empty and cache it
        var empty = new ConversationHistory();
        conversationCache.put(conversationId, empty);
        return empty;
    }

    /** The conversation's entry under this crew's key in the crew's own bucket. */
    KeyValueEntry readConversationEntry(KeyValue kv, String conversationId)
            throws IOException, JetStreamApiException {
        return kv.get(natsProvider.scope().conversationKey(conversationId));
    }

    /**
     * Persist conversation history to NATS KV. Degrades gracefully — logs warning on failure.
     */
    private void persistConversationHistory(String conversationId, ConversationHistory history) {
        try {
            var conn = natsProvider.getConnection();
            if (conn == null) {
                log.debug("NATS unavailable — conversation {} is in-memory only", truncate(conversationId, LOG_ID_PREVIEW_CHARS));
                return;
            }
            var kv = conn.keyValue(natsProvider.scope().conversationsBucket());
            kv.put(natsProvider.scope().conversationKey(conversationId), serializeHistory(history));
        } catch (Exception e) {
            log.warn("Failed to persist conversation {} to KV: {}", truncate(conversationId, LOG_ID_PREVIEW_CHARS), LogContent.reason(e));
        }
    }

    // Manual JSON (de)serialization for ConversationHistory.
    //
    // Jackson bean and record (de)serialization fail silently in GraalVM native
    // because reflection metadata isn't generated for these types — the bean
    // serializer emits an empty object and reflection-based readValue produces
    // an instance with no fields populated. The discussion still completes, so
    // the bug presents as multi-turn history quietly disappearing across pod
    // restarts under native, while passing under JVM. Manual node navigation
    // avoids reflection entirely.
    static byte[] serializeHistory(ConversationHistory history) throws IOException {
        var root = mapper.createObjectNode();
        root.put("lastAccessed", history.lastAccessed.toString());
        var turnsArr = root.putArray(KEY_TURNS);
        for (var turn : history.turns) {
            var node = turnsArr.addObject();
            node.put(FIELD_QUERY, turn.query());
            node.put(FIELD_RESPONSE, turn.response());
            node.put(FIELD_THREAD_ID, turn.threadId());
            node.put(FIELD_TIMESTAMP, turn.timestamp());
        }
        return mapper.writeValueAsBytes(root);
    }

    static ConversationHistory deserializeHistory(byte[] bytes) throws IOException {
        var root = mapper.readTree(bytes);
        var history = new ConversationHistory();
        var lastAccessedNode = root.get("lastAccessed");
        if (lastAccessedNode != null && !lastAccessedNode.isNull()) {
            try {
                history.lastAccessed = Instant.parse(lastAccessedNode.asText());
            } catch (Exception e) {
                history.lastAccessed = Instant.now();
            }
        }
        var turnsNode = root.get(KEY_TURNS);
        if (turnsNode != null && turnsNode.isArray()) {
            for (var t : turnsNode) {
                history.turns.add(new ConversationTurn(
                        textOrEmpty(t, FIELD_QUERY),
                        textOrEmpty(t, FIELD_RESPONSE),
                        textOrEmpty(t, FIELD_THREAD_ID),
                        textOrEmpty(t, FIELD_TIMESTAMP)
                ));
            }
        }
        return history;
    }

    private static String textOrEmpty(JsonNode node, String field) {
        var n = node.get(field);
        return n == null || n.isNull() ? "" : n.asText();
    }

    /**
     * Format conversation context as readable text for LLM prompts.
     */
    static String formatConversationContext(List<?> context) {
        if (context == null || context.isEmpty()) return "";
        var turns = new StringBuilder();
        for (var item : context) {
            if (item instanceof Map<?, ?> turn) {
                turns.append("Q: ").append(turn.get(FIELD_QUERY)).append("\n");
                turns.append("A: ").append(turn.get(FIELD_RESPONSE)).append("\n\n");
            }
        }
        return PromptFiles.render(CONTEXT_FILE, "discussion", Map.of(KEY_TURNS, turns.toString())) + "\n\n";
    }

    /**
     * Names where the coordinator's advisory call ran: the model and server the
     * scheduler placed it on. Without a known call, the coordinator's configured model
     * and the accelerator of its configured endpoint.
     */
    // Visible for testing
    void putRanOn(Map<String, Object> metadata, ModelUse ranOn) {
        List<ModelUse> uses = ranOn == null ? List.of() : List.of(ranOn);
        AcceleratorLabels.put(metadata,
                ModelAttribution.acceleratorLabel(uses, AcceleratorLabels.fromEndpoint(ModelBinding.staticEndpoint(properties))));
        metadata.put(FIELD_MODEL_NAME, ModelBinding.modelName(properties.model().model()));
        metadata.putAll(ModelAttribution.of(uses));
    }

    /**
     * Adds the advisory call's wait for its first token, and whether its model loaded
     * first, so the dashboard can mark that wait as a pale prefix of the inference span;
     * nothing when there was no timed call.
     */
    static void putFirstToken(Map<String, Object> metadata, ChatService.LastSimpleCall last) {
        if (last != null && last.firstTokenMs() > 0) {
            metadata.put("firstTokenMs", last.firstTokenMs());
            metadata.put("coldStart", last.coldStart());
        }
    }
}
