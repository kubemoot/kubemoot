package ai.kubemoot.agent.chat;

import ai.kubemoot.agent.prompt.PromptFiles;
import ai.kubemoot.agent.util.Stopwatch;
import ai.kubemoot.agent.logging.LogContent;
import ai.kubemoot.agent.requester.Caller;
import ai.kubemoot.agent.requester.CallerScope;
import ai.kubemoot.agent.requester.Requester;
import ai.kubemoot.agent.requester.Principal;
import ai.kubemoot.agent.requester.RequesterScope;
import ai.kubemoot.agent.requester.TurnContext;
import ai.kubemoot.agent.config.AgentProperties;
import ai.kubemoot.agent.modelserver.ModelBinding;
import ai.kubemoot.agent.mcp.McpClientService;
import ai.kubemoot.agent.mcp.WorkspaceTools;
import ai.kubemoot.agent.mcp.WorkspaceScope;
import ai.kubemoot.agent.nats.AgentHeartbeatService;
import ai.kubemoot.agent.nats.DiscussionOrchestrator;
import ai.kubemoot.agent.modelserver.CandidatePolicy;
import ai.kubemoot.agent.modelserver.ChatModelPool;
import ai.kubemoot.agent.tracing.AgentTrace;
import ai.kubemoot.agent.modelserver.StaticEndpointProber;
import ai.kubemoot.agent.modelserver.CallObservation;
import ai.kubemoot.agent.modelserver.CallPlacement;
import ai.kubemoot.agent.modelserver.CallUsage;
import ai.kubemoot.agent.modelserver.CallPlanner;
import ai.kubemoot.agent.modelserver.PlacementFeasibility;
import ai.kubemoot.agent.modelserver.PlacementUnavailableException;
import ai.kubemoot.agent.modelserver.ServerSelector;
import ai.kubemoot.agent.modelserver.ServerState;
import ai.kubemoot.agent.modelserver.StreamedChat;
import ai.kubemoot.agent.rag.RagClient;
import ai.kubemoot.agent.signal.SignalScope;
import com.fasterxml.jackson.databind.ObjectMapper;
import dev.langchain4j.agent.tool.ToolSpecification;
import dev.langchain4j.data.message.AiMessage;
import dev.langchain4j.data.message.ChatMessage;
import dev.langchain4j.data.message.SystemMessage;
import dev.langchain4j.data.message.ToolExecutionResultMessage;
import dev.langchain4j.data.message.UserMessage;
import dev.langchain4j.model.chat.ChatModel;
import dev.langchain4j.model.chat.StreamingChatModel;
import dev.langchain4j.model.chat.request.ChatRequest;
import dev.langchain4j.model.chat.response.ChatResponse;
import dev.langchain4j.service.tool.ToolExecutor;
import jakarta.enterprise.context.ApplicationScoped;
import jakarta.inject.Inject;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

import java.io.IOException;
import java.nio.file.Files;
import java.nio.file.Path;
import java.time.Duration;
import java.nio.charset.StandardCharsets;
import java.time.Instant;
import java.util.ArrayList;
import java.util.Collection;
import java.util.Comparator;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.function.BooleanSupplier;
import java.util.Map;
import java.util.Optional;
import java.util.concurrent.ConcurrentHashMap;
import java.util.concurrent.atomic.AtomicReference;

/**
 * Chat service that orchestrates LLM interactions with RAG, MCP tools,
 * and async NATS discussion-based multi-agent collaboration.
 */
@ApplicationScoped
public class ChatService {

    private static final Logger log = LoggerFactory.getLogger(ChatService.class);

    private static final String STATIC_FALLBACK = "static fallback"; // scheduler-outcome reason label

    /** The prompt file that holds the headings and notes written around the context of a turn. */
    private static final String BLOCKS_FILE = "context-blocks.md";
    private static final String LIMIT_KEY = "limit";

    private final ChatModel chatModel;
    private final RagClient ragClient;
    private final DiscussionOrchestrator discussionOrchestrator;

    /** Writes each tool call of every agent as its own workspace object; null in tests that do not use it. */
    @Inject
    CallArtifactStore callArtifactStore;

    private final AgentProperties properties;
    private final AgentHeartbeatService heartbeatService;
    private final ObjectMapper objectMapper;
    private final Map<String, Conversation> conversations = new ConcurrentHashMap<>();

    /**
     * JIT server selection (optional — null in unit tests). When present,
     * the mulling path asks the selector for the freest server at call
     * time and uses {@link #chatModelPool} to materialise a ChatModel for
     * that endpoint. When null (tests, or when NATS state isn't available
     * yet), mulling falls back to the static {@link
     * #chatModel}. See [[Epic - JIT GPU Scheduling]] / Card #2.
     */
    private final ServerSelector serverSelector;
    private final ChatModelPool chatModelPool;
    /**
     * NATS-independent fallback prober. With no server state (NATS stalled, operator
     * restart window) it asks the static endpoint what it serves through the
     * OpenAI-compatible model list, which every engine answers. Null in unit tests.
     */
    private final StaticEndpointProber staticProber;
    /** v2 JIT-scheduling: atomic VRAM-footprint claim/release per call. See docs/scheduler.md. */
    private final ai.kubemoot.agent.modelserver.TicketManager ticketManager;
    /**
     * Waits for GPU capacity when every GPU that could hold the model is busy.
     * Null in unit tests that do not exercise waiting: a busy cluster then stands
     * aside at once with reason accelerator-busy.
     */
    private final ai.kubemoot.agent.modelserver.GpuCapacityWaiter capacityWaiter;
    /** Other models a mulling call may use when one is warm with room. Null: bound model only. */
    private final ai.kubemoot.agent.modelserver.CandidatePolicy candidatePolicy;
    /** Places mulling calls and plans an agent's first call at selection. */
    private final CallPlacement callPlanner;
    /** Records each model request for the scheduler's learned history; null in tests that do not need it. */
    private final ai.kubemoot.agent.modelserver.PerformanceHistory performanceHistory;

    /**
     * Crew working memory. Recalled facts are auto-injected into the system
     * context every query (so agents start knowing what the crew learned), and
     * {@code REMEMBER:} directives in responses are persisted. Null in unit
     * tests; guarded at every use. See [[Crew Working Memory]].
     */
    private final ai.kubemoot.agent.memory.CrewMemory crewMemory;

    // The triage model: its static endpoint (used when the scheduler cannot place the call) and its name.

    // Tool specs + executors cached after init
    private final McpClientService mcpClient;
    /** The agent's MCP tools, swapped as one value so readers never see a half-updated set. */
    private final AtomicReference<ToolSet> toolSet = new AtomicReference<>();

    /**
     * The tools of the person whose turn runs on this thread, when the turn has one; see
     * {@link #bindCallerTools}. Null outside such a turn, and then {@link #toolSet} is the list.
     */
    private final ThreadLocal<ToolSet> turnTools = new ThreadLocal<>();

    /**
     * The current tool set; one read, so a caller works with a single consistent snapshot. Inside a
     * turn that serves a person it is that person's tools, otherwise the agent's shared set.
     */
    private ToolSet tools() {
        var turn = turnTools.get();
        return turn != null ? turn : toolSet.get();
    }

    /**
     * Makes the tools of a turn the ones {@code caller} may use until the returned scope is closed,
     * then restores the previous ones. The gateway lists tools per person (a server that carries the
     * person's credential offers only what that person's account gets), so a tool the person cannot
     * use is not in the turn's tool list, the system prompt's tool names or the loop. A caller with no
     * verified person, and an agent in direct mode, keep the shared set.
     */
    public RequesterScope.Scope bindCallerTools(Caller caller) {
        var previous = turnTools.get();
        setTurnTools(callerToolSet(caller));
        return () -> setTurnTools(previous);
    }

    private void setTurnTools(ToolSet set) {
        if (set == null) {
            turnTools.remove();
        } else {
            turnTools.set(set);
        }
    }

    /** The tools the caller may use, or null when the turn is not for a verified person. */
    private ToolSet callerToolSet(Caller caller) {
        if (mcpClient == null || !mcpClient.servesPerson(caller)) {
            return null;
        }
        return ToolSet.of(mcpClient.getToolSpecifications(caller));
    }

    /** The agent's tools for this turn: a reading turn has the workspace tools alone, since it gathers nothing. */
    private List<ToolSpecification> turnSpecs() {
        return tools().specs().stream().filter(spec -> offeredThisTurn(spec.name())).toList();
    }

    private static boolean offeredThisTurn(String toolName) {
        return !ReadingScope.active() || WorkspaceTools.isWorkspace(toolName);
    }

    /**
     * The tools offered in a tool loop: the agent's MCP tools and, during a discussion turn whose
     * archetype declares signals, the built-in signal tool (see {@link SignalScope}). An MCP tool
     * of the same name is left out, since the built-in one answers the call. Once the agent has
     * recorded its verdict the signal tool is no longer offered: the verdict ends the signalling
     * and the model's next reply is its answer.
     */
    private List<ToolSpecification> loopSpecs() {
        var specs = turnSpecs();
        var scope = SignalScope.current();
        if (scope == null) {
            return specs;
        }
        var offered = new ArrayList<ToolSpecification>(specs.size() + 1);
        for (var spec : specs) {
            if (!scope.handles(spec.name())) {
                offered.add(spec);
            }
        }
        if (scope.call().isEmpty()) {
            offered.add(scope.spec());
        }
        return offered;
    }
    /** This agent's characters per prompt token, learned from the engine's reported prompt sizes. */
    private final CharsPerToken charsPerToken = new CharsPerToken();

    /** What this agent's context costs, as observed; the heartbeat reports it. */
    private final ai.kubemoot.agent.context.ContextMeter contextMeter = new ai.kubemoot.agent.context.ContextMeter();

    /** Tool specifications in the order offered to the model, and the executor for each. */
    record ToolSet(List<ToolSpecification> specs, Map<ToolSpecification, ToolExecutor> executors) {
        static ToolSet of(Map<ToolSpecification, ToolExecutor> executors) {
            // Sorted by name: the tool list is part of the prompt a cache holds, so it renders the same
            // whatever order the gateway listed the tools in.
            var sorted = executors.keySet().stream()
                    .sorted(Comparator.comparing(ToolSpecification::name)).toList();
            return new ToolSet(sorted, Map.copyOf(executors));
        }
    }

    /**
     * The most recent simple call's wait for its first token, and whether its model had
     * to load first (then the wait includes the load). One value, so both always
     * describe the same call; {@link #NONE} before any call and after a failed one.
     */
    public record LastSimpleCall(long firstTokenMs, boolean coldStart) {
        public static final LastSimpleCall NONE = new LastSimpleCall(0L, false);
    }

    private final AtomicReference<LastSimpleCall> lastSimpleCall = new AtomicReference<>(LastSimpleCall.NONE);

    /** How long a simple (advisory or synthesis) call may take. */
    private static final Duration SIMPLE_CALL_TIMEOUT = Duration.ofMinutes(5);
    private static final int TRIAGE_MAX_TOKENS = 2048;

    /** The agent's temperature, or null when unset so the request sends none and the model's own setting applies. */
    private Double agentTemperature() {
        return properties.model().temperature().orElse(null);
    }

    /** The triage call's temperature, or null when unset: the model's own setting applies. */
    private Double triageTemperature() {
        return properties.triageModel().temperature().orElse(null);
    }

    @Inject
    @SuppressWarnings("java:S107") // CDI constructor: one parameter per collaborator
    public ChatService(
            ChatModel chatModel,
            RagClient ragClient,
            McpClientService mcpClient,
            DiscussionOrchestrator discussionOrchestrator,
            AgentProperties properties,
            AgentHeartbeatService heartbeatService,
            ObjectMapper objectMapper,
            ServerSelector serverSelector,
            ChatModelPool chatModelPool,
            ai.kubemoot.agent.memory.CrewMemory crewMemory,
            ai.kubemoot.agent.modelserver.TicketManager ticketManager,
            StaticEndpointProber staticProber,
            ai.kubemoot.agent.modelserver.GpuCapacityWaiter capacityWaiter,
            ai.kubemoot.agent.modelserver.CandidatePolicy candidatePolicy,
            CallPlacement callPlanner,
            ai.kubemoot.agent.modelserver.PerformanceHistory performanceHistory
    ) {
        this.chatModel = chatModel;
        this.ragClient = ragClient;
        this.discussionOrchestrator = discussionOrchestrator;
        this.properties = properties;
        this.heartbeatService = heartbeatService;
        this.objectMapper = objectMapper;
        this.serverSelector = serverSelector;
        this.chatModelPool = chatModelPool;
        this.crewMemory = crewMemory;
        this.ticketManager = ticketManager;
        this.staticProber = staticProber;
        this.capacityWaiter = capacityWaiter;
        this.candidatePolicy = candidatePolicy;
        this.callPlanner = callPlanner != null ? callPlanner
                : new CallPlanner(serverSelector, ticketManager, null);
        this.performanceHistory = performanceHistory;

        log.info("Triage model: {} @ {}", triageModelId(), triageEndpoint());

        // Register MCP tools. Tools are discovered via the MCPGateway/McpClientService
        // and exposed uniformly to the agent; every tool uses the same MCP path. No built-in tools live in agent-runtime.
        this.mcpClient = mcpClient;
        toolSet.set(ToolSet.of(mcpClient.getToolSpecifications()));
        heartbeatService.reportContextFrom(contextMeter);
        measureContextAtStart();

        boolean discussionEnabled = discussionOrchestrator != null && discussionOrchestrator.isEnabled();
        log.info("Chat service initialized: {} MCP tools, discussion={} for agent: {}",
                tools().specs().size(), discussionEnabled, properties.agentName());
    }

    /**
     * Measures the system prompt and the tool list once the agent is built, so its context is
     * reported before its first call. Measuring is observation: a failure here never stops the agent.
     */
    private void measureContextAtStart() {
        try {
            loadSystemPrompt();
            contextMeter.toolsOffered(tools().specs());
        } catch (RuntimeException e) {
            log.debug("Could not measure the agent's context at start: {}", LogContent.reason(e));
        }
    }

    public ChatResult chat(ChatRequest request) {
        // For coordinators with discussion enabled, try async collaboration first
        if (discussionOrchestrator != null && discussionOrchestrator.isEnabled()) {
            var orchestrateResult = discussionOrchestrator.orchestrate(request.message(), request.conversationId(), request.crew(),
                    request.requester());
            if (orchestrateResult != null && orchestrateResult.response() != null) {
                return new ChatResult(request.conversationId(), orchestrateResult.response(),
                        configuredModel(), orchestrateResult.threadId());
            }
            // Timeout or no synthesis — fall through to async notice
            String threadId = orchestrateResult != null ? orchestrateResult.threadId() : null;
            return directAnswer(request, threadId);
        }

        // Direct answer path (toolers via HTTP, coordinators without discussion,
        // and the fitness judge). This is NOT a tooler board contribution, so
        // raw tool output is never returned here - a tool-calling agent on this
        // path (e.g. the judge calling collect_scenario) MUST reason to its own
        // answer/verdict, never dump the raw tool result. Only the discussion
        // contribution path (directChat below) emits raw output, and only for
        // role=tooler. See [[Tooler Raw Output Must Not Leak To Judge]].
        return directLlmCall(request, false, false);
    }

    /**
     * Direct inference path — skips discussion orchestration.
     * Used by RtfmSubscriber. Not a tooler board contribution, so no raw output.
     */
    public ChatResult directChat(ChatRequest request) {
        return directLlmCall(request, false, false);
    }

    /**
     * Direct inference path with optional RAG skip — the discussion contribution
     * path (DiscussionSubscriber.runMullingInference).
     * When skipRag=true, skips RAG context query — used in discussion evaluation
     * where the thread already provides full context via formatThread().
     *
     * Raw tool output is the tooler contract: a role=tooler agent posts its raw
     * tool results to the board for an Analyst/Coordinator to process. Any other
     * role (analyst, coordinator, observer, or a roleless agent defaulting to
     * tooler) reasons to its own text instead - raw output only makes sense when
     * a downstream board participant will consume it.
     */
    public ChatResult directChat(ChatRequest request, boolean skipRag) {
        return directChat(request, skipRag, ai.kubemoot.agent.modelserver.CapacityWait.NONE);
    }

    /**
     * The discussion contribution path with a capacity wait: when every GPU that
     * could hold the model is busy, the call waits for capacity (announcing it
     * through {@code wait}) instead of standing aside at once.
     */
    public ChatResult directChat(ChatRequest request, boolean skipRag,
                                 ai.kubemoot.agent.modelserver.CapacityWait wait) {
        boolean toolerRawOutput = contributesRawOutput();
        requireDeclaredTools(toolerRawOutput);
        return directLlmCall(request, skipRag, toolerRawOutput, wait);
    }

    /**
     * True when the turn's contribution is its raw tool output. A reading turn answers with what it
     * found instead, and an oversized result tells it to ask for less.
     */
    boolean contributesRawOutput() {
        return "tooler".equals(properties.discuss().role()) && !ReadingScope.active();
    }

    /**
     * Fail before any model call when the tools this agent's spec declares are not on the tool
     * list the runtime fetched: a model asked to use tools it was not given answers from nothing.
     * The failure reaches the board as a failure signal naming the missing tools and their source.
     * A tooler needs every declared tool; any other role needs at least one (see
     * {@link ToolAvailability}). An agent that declares no tools is not checked.
     */
    private void requireDeclaredTools(boolean tooler) {
        var enabled = properties.enabledTools().orElse(List.of());
        if (enabled.isEmpty()) {
            return;
        }
        var availability = currentAvailability(enabled, tooler);
        if (!availability.unmet(tooler)) {
            if (availability.anyMissing()) {
                log.warn("Agent {} continues without declared tools {}", properties.agentName(),
                        availability.missing());
            }
            return;
        }
        String source = mcpClient == null ? "its MCP tool source" : mcpClient.describeToolSource();
        log.warn("Agent {} lacks declared tools {}: tool list from {}", properties.agentName(),
                availability.missing(), source);
        // The source address goes to the log and the failure's lastError, not the board message.
        throw new ToolCallFailure(ToolCallFailure.FailureType.TOOLS_UNAVAILABLE,
                String.join(",", availability.missing()), source, availability.missing().size(),
                "Tools unavailable: agent " + properties.agentName() + " declares "
                        + String.join(", ", availability.missing()) + " but the MCP tool source does not offer "
                        + (availability.missing().size() == 1 ? "it" : "them") + "."
                        + ambiguityNote(availability.missing()) + " The model was not called.");
    }

    /**
     * The declared tools against the list the agent holds. A list that does not meet them is read once
     * more first, whatever its age, so a gateway that could not answer an earlier read is asked again.
     */
    private ToolAvailability currentAvailability(List<String> enabled, boolean tooler) {
        refreshTools();
        var availability = availabilityOf(enabled);
        if (!availability.unmet(tooler) || mcpClient == null) {
            return availability;
        }
        // Whether this read changed the list says nothing: another turn's read may have replaced it
        // between the check above and now, so the answer comes from the list as it is after the read.
        mcpClient.reloadGatewayTools();
        adoptGatewayTools();
        return availabilityOf(enabled);
    }

    private ToolAvailability availabilityOf(List<String> enabled) {
        return ToolAvailability.of(enabled, properties.disabledTools().orElse(List.of()), availableDeclarations());
    }

    /**
     * What the agent declared and the model is given: the tool names it sees and each tool's declared forms.
     * It reads the shared set when called at selection, before a turn binds a person's tools: the names go only
     * to the availability check and its failure message, never into a prompt.
     */
    private Collection<String> availableDeclarations() {
        var available = new LinkedHashSet<>(tools().specs().stream().map(ToolSpecification::name).toList());
        if (mcpClient != null) {
            available.addAll(mcpClient.offeredDeclarations());
        }
        return available;
    }

    /** Names the servers that offer a declared tool the agent did not say a server for, so it can. */
    private String ambiguityNote(List<String> missing) {
        var ambiguous = mcpClient == null ? Map.<String, List<String>>of() : mcpClient.ambiguousDeclarations();
        var notes = missing.stream().filter(ambiguous::containsKey)
                .map(name -> " " + name + " is offered by several servers (" + String.join(", ", ambiguous.get(name))
                        + "); declare it as <server>/" + name + ".")
                .toList();
        return String.join("", notes);
    }

    private ChatResult directAnswer(ChatRequest request, String threadId) {
        log.info("Discussion timed out for coordinator {}, returning async notice", properties.agentName());
        return new ChatResult(request.conversationId(),
            "The tooler agents are still working on your question but haven't finished yet. " + // person-facing
            "This can happen when many agents are queued on shared accelerator capacity. " +
            "Please try asking again in a moment.",
            configuredModel(), threadId);
    }

    private ChatResult directLlmCall(ChatRequest request, boolean skipRag, boolean toolerRawOutput) {
        return directLlmCall(request, skipRag, toolerRawOutput, ai.kubemoot.agent.modelserver.CapacityWait.NONE);
    }

    private ChatResult directLlmCall(ChatRequest request, boolean skipRag, boolean toolerRawOutput,
                                     ai.kubemoot.agent.modelserver.CapacityWait wait) {
        // Bound first: the system prompt names the tools, and it must name only the person's.
        try (var callerTools = bindCallerTools(request.caller())) {
            return directLlmCallForCaller(request, skipRag, toolerRawOutput, wait);
        }
    }

    /**
     * Whether the discussion a call serves has ended, asked between the calls of its turn. A call that
     * serves no discussion waits with {@code CapacityWait.NONE}, whose answer means only that it never waits.
     */
    private static BooleanSupplier threadEndOf(ai.kubemoot.agent.modelserver.CapacityWait wait) {
        return () -> wait != ai.kubemoot.agent.modelserver.CapacityWait.NONE && wait.threadEnded();
    }

    private ChatResult directLlmCallForCaller(ChatRequest request, boolean skipRag, boolean toolerRawOutput,
                                              ai.kubemoot.agent.modelserver.CapacityWait wait) {
        var conversation = conversations.computeIfAbsent(request.conversationId(), Conversation::new);

        // Query RAG for context (skip in discussion path where thread provides context)
        String ragContext = skipRag ? null : ragClient.queryForContext(request.retrievalText());

        // Build message list
        List<ChatMessage> messages = new ArrayList<>();
        String systemPromptText = buildSystemMessage(ragContext, request.discussionThreadId(), request.retrievalText(),
                request.requester(), request.caller() == null ? null : request.caller().principal());
        if (!systemPromptText.isEmpty()) {
            messages.add(new SystemMessage(systemPromptText));
        }
        messages.addAll(conversation.getMessages());
        var userMessage = new UserMessage(request.message());
        messages.add(userMessage);
        conversation.addMessage(userMessage);

        // JIT server selection is hoisted OUT of callWithToolLoop so
        // observed latency can be recorded in a finally block — including
        // for the failure path. Previous version only recorded on success,
        // so slow-and-failed calls (the most important signal to capture)
        // were never observed, defeating the self-correcting purpose of
        // the feedback loop. A failed call that goes unrecorded lets the
        // scheduler pick the same server again.
        // Phase D: estimate this call's KV-cache need from the prompt's
        // char count so the predictor can gate against in-flight + this-call
        // KV pressure. Crude chars/4 with a safety pad; tighter accuracy
        // via real tokenizer comes in Phase D2 (operator /api/show probe).
        int promptCharCount = PromptSize.chars(messages, loopSpecs());
        MullingPick pick = pickMullingChatModel(promptCharCount, wait, request.discussionThreadId(),
                CallObservation.KIND_TOOL_TURN);
        String serverName = pick.serverName();
        // Outbound wire trace: the exact model + endpoint this call will send to
        // Ollama. Pair with OLLAMA_DEBUG on the server to confirm the wire model
        // matches what the scheduler intended (this line records what the runtime believes it sent).
        log.info("OUTBOUND inference (tool-loop): agent={} endpoint={} model={} server={} reason={}",
                properties.agentName(), pick.endpoint(), pick.modelName(),
                serverName.isEmpty() ? "static" : serverName, pick.pickReason());
        var callStart = Stopwatch.start();
        ToolLoopResult loopResult;
        ToolCallLedger ledger = null;
        // Stays true for any Throwable escaping the loop (timeouts, 5xx, ToolCallFailure
        // with an infrastructure cause, or an Error): the circuit-breaker input.
        boolean callFailed = true;
        // counts every request the loop sends, so a loop that fails part way still reports what it used
        var tally = new ai.kubemoot.agent.modelserver.UsageTally();
        try (var requesterScope = RequesterScope.bind(request.requester());
             var callerScope = CallerScope.bind(request.caller());
             var workspaceScope = WorkspaceScope.bind(threadPrefixOf(request.discussionThreadId()))) {
            ledger = loopLedger(request.discussionThreadId(), toolerRawOutput, readersWindow(pick));
            loopResult = callWithToolLoop(messages,
                    tally.counting(observed(pick, CallObservation.KIND_TOOL_TURN)),
                    serverName, pick.pickReason(), toolerRawOutput, contextLengthOf(pick), ledger,
                    threadEndOf(wait));
            callFailed = false;
        } catch (TurnStoppedException e) {
            callFailed = false; // the discussion ended: nothing is wrong with the server
            throw e;
        } finally {
            // ALWAYS record observed latency, even on ToolCallFailure -
            // the failed-call duration is exactly the signal we need to
            // steer subsequent picks away from the bad server.
            long callDurationMs = callStart.elapsedMs();
            recordSchedulerOutcome(pick, serverName, callDurationMs, callFailed, tally.total());
        }
        heartbeatService.recordInference();

        // Persist any REMEMBER: directives the agent emitted (durable facts it
        // learned this turn) to crew working memory, and strip them from the
        // user-facing text — they are control directives, not content.
        String text = loopResult.text();
        String beside = loopResult.beside();
        if (crewMemory != null) {
            // Facts come only from what the model itself wrote, never from tool output.
            // The person a fact is about is the turn's verified principal, set from the thread, never by the model.
            crewMemory.persistDirectives(loopResult.modelText(), properties.agentName(), learnedIn(request),
                    request.caller() == null ? null : request.caller().principal());
            if (!loopResult.contributionIsToolOutput()) {
                text = crewMemory.stripDirectives(text);
                beside = crewMemory.stripDirectives(beside);
            }
        }

        text = posted(loopResult, request, text);

        conversation.addMessage(new AiMessage(remembered(loopResult, ledger, toolerRawOutput, beside, text)));
        return new ChatResult(request.conversationId(), text, pick.modelName(), null,
                loopResult.inputTokens(), loopResult.outputTokens(),
                serverName, loopResult.pickReason(), pick.evicted(),
                List.of(new ModelUse(pick.modelName(), serverName, pick.call())),
                filesAndGrounding(loopResult, ledger), loopResult.tools(), beside);
    }

    /** The reply as a discussion gets it: no line of it can pose as the runtime's own. Raw output is left alone. */
    private static String posted(ToolLoopResult loopResult, ChatRequest request, String text) {
        boolean ownWords = !loopResult.contributionIsToolOutput() && request.discussionThreadId() != null;
        return ownWords ? CallManifest.defuseReplyLines(text) : text;
    }

    /**
     * What the conversation keeps of a turn: what the agent wrote, and for a tooler with no statement
     * after it, the descriptions of its files, which were the whole of its reply.
     */
    private static String remembered(ToolLoopResult loopResult, ToolCallLedger ledger, boolean tooler,
                                     String beside, String text) {
        String written = TurnContribution.join(beside, text);
        return tooler && text.isEmpty()
                ? TurnContribution.leading(written, filesOf(loopResult, ledger)) : written;
    }

    /** The files of the agent's calls; for an agent with tools that called none, the line that says so. */
    private String filesAndGrounding(ToolLoopResult loopResult, ToolCallLedger ledger) {
        String files = filesOf(loopResult, ledger);
        return files.isEmpty() ? noCallOf(loopResult, ledger, properties.agentName(), tools().specs().size(),
                workOf(CallObservation.KIND_TOOL_TURN)) : files;
    }

    /**
     * A finding by an agent that was offered tools and called none says so, in the finding the fact-checkers
     * read: the answer's grounding is a fact about it, recorded for them to weigh. Empty when the agent made a
     * call, was offered no tool, wrote nothing, or has no ledger (a tooler that keeps its raw output).
     * Only an agent whose work is to gather or calculate is held to a call: a reviewer's evidence is its
     * working shown inline in the review message, so the marker is never set on it (decided by the agent's
     * declared work, which its role and phase imply, never by its name).
     */
    static String noCallOf(ToolLoopResult loopResult, ToolCallLedger ledger, String agent, int toolCount, String work) {
        boolean called = ledger == null || ledger.holdsOutput() || loopResult.contributionIsToolOutput();
        boolean heldToACall = ai.kubemoot.agent.modelserver.AgentWork.restsOnCalls(work) && toolCount > 0;
        boolean wrote = !TurnContribution.join(loopResult.beside(), loopResult.text()).isBlank();
        if (called || !heldToACall || !wrote) {
            return "";
        }
        return CallManifest.noCallLine(agent, toolCount);
    }

    /**
     * The ledger that lists this agent's tool calls in its contribution, or null when it has none.
     * Every agent in a discussion stores every call, its result and its working (the arguments),
     * whatever its declared workspace access: the access decides which workspace tools an agent
     * has, not whether the other agents can review its calls. Without a store the agent lists its
     * calls and posts the results that fit, and writes nothing; a raw-output tooler without a store
     * keeps gathering the whole text, which is its contribution.
     */
    private ToolCallLedger loopLedger(String threadId, boolean toolerRawOutput, java.util.OptionalLong window) {
        if (callArtifactStore != null) {
            return ToolCallLedger.forLoop(callArtifactStore, threadId, properties.agentName(), window);
        }
        return toolerRawOutput ? null : ToolCallLedger.unstoredForLoop(threadId, properties.agentName(), window);
    }

    /** The key prefix of the discussion thread's stored results; null outside a thread or without a store. */
    private String threadPrefixOf(String discussionThreadId) {
        boolean inThread = callArtifactStore != null && discussionThreadId != null && !discussionThreadId.isBlank();
        return inThread ? callArtifactStore.threadPrefix(discussionThreadId) : null;
    }

    /**
     * The context window of the models that will read this agent's contribution, in tokens: the
     * smallest window among the servers that hold the agent's model, else the window of the server
     * picked for this turn, else empty. {@link DiscussionRoom} sizes the results posted in the
     * discussion from it.
     */
    private java.util.OptionalLong readersWindow(MullingPick pick) {
        java.util.OptionalLong smallest = simpleCallContextTokens();
        if (smallest.isPresent()) {
            return smallest;
        }
        long picked = contextLengthOf(pick);
        return picked > 0 ? java.util.OptionalLong.of(picked) : java.util.OptionalLong.empty();
    }

    /**
     * The file descriptions that go with the agent's statement: the manifest of the files its tool
     * calls produced. A tooler that wrote a statement posts it before the manifest; one that wrote none posts
     * the manifest as its text and adds nothing here; an agent that made no tool call has no files.
     */
    static String filesOf(ToolLoopResult loopResult, ToolCallLedger ledger) {
        boolean describes = ledger != null && ledger.holdsOutput() && !loopResult.contributionIsToolOutput();
        return describes ? ledger.manifest() : "";
    }

    /**
     * Result of the tool loop including accumulated token counts AND the
     * server name the JIT-selector chose for this call. serverName is
     * empty when the call fell back to the static Quarkus-injected
     * ChatModel (selector unwired or NATS unavailable). Used by the
     * caller to attribute the inference to a specific server in the
     * agent's outbound signal metadata ([[Per-Call Server Attribution]]).
     *
     * <p>{@code modelText} is everything the model itself wrote across the loop
     * (every assistant turn, never a tool result); crew-memory directives are
     * read from it. {@code contributionIsToolOutput} is true when {@code text}
     * is the raw tool output, which must reach the crew byte-identical.
     */
    record ToolLoopResult(String text, String modelText, boolean contributionIsToolOutput,
                          long inputTokens, long outputTokens, String serverName, String pickReason,
                          ToolOutcome tools, String beside) {
        ToolLoopResult {
            beside = beside == null ? "" : beside;
        }

        /** A result before the loop adds what its tool calls came to. */
        ToolLoopResult(String text, String modelText, boolean contributionIsToolOutput,
                       long inputTokens, long outputTokens, String serverName, String pickReason) {
            this(text, modelText, contributionIsToolOutput, inputTokens, outputTokens, serverName, pickReason,
                    null, "");
        }

        ToolLoopResult withTools(ToolOutcome outcome) {
            return new ToolLoopResult(text, modelText, contributionIsToolOutput, inputTokens, outputTokens,
                    serverName, pickReason, outcome, beside);
        }

        /** The same result with {@code newText}, the agent's own words, after what it wrote beside its signal. */
        ToolLoopResult carrying(String newText, String signalText) {
            return new ToolLoopResult(newText, modelText, false, inputTokens, outputTokens,
                    serverName, pickReason, tools, signalText);
        }
    }

    /** Times one tool loop may drop large earlier tool results and retry after the server rejects its prompt. */
    static final int MAX_REJECTION_RECOVERIES = 2;

    // Bounded-retry thresholds for tool failures inside callWithToolLoop.
    // Tunable; revisit when more diverse tool failure modes appear.
    /**
     * Per-tool repeat cap: a tool that fails this many times, the latest failure being a repeat
     * (the same call or the same error text again), aborts the loop. The model is stuck.
     */
    static final int MAX_SAME_TOOL_FAILURES = 2;
    /**
     * Per-tool budget for a model that is correcting itself: each failure came with new arguments
     * and a new error text, the first failure included. A tool that fails this many times aborts
     * the loop, so a model that keeps guessing still stops. For one tool this equals
     * {@link #MAX_TOTAL_TOOL_FAILURES}; the total cap bounds corrections spread across tools. An error such as "no such column ...
     * the columns are: ..." tells the model how to fix the call, and it needs more than one try.
     */
    static final int MAX_CORRECTING_TOOL_FAILURES = 4;
    /** Cluster-wide failure cap — total tool errors across all tools in this loop. */
    static final int MAX_TOTAL_TOOL_FAILURES = 4;
    /**
     * Wall-clock cap on the entire mulling loop. Bounds total elapsed
     * time across successful-but-slow iterations — the case that
     * iteration-count and per-call-timeout caps miss. When the loop
     * runs past this cap it fails with a LOOP_TIME_EXCEEDED failure
     * signal, so the coordinator settles and the synthesis is honest.
     */
    static final long MAX_LOOP_WALL_CLOCK_MS = 5L * 60L * 1000L; // 5 minutes

    // Max retries for an empty-AND-no-tools turn before the forced-answer
    // fallback. A small model can return an empty
    // turn WITHOUT calling any tool - it never engaged. One retry was not
    // enough; more attempts give the model more chances to call its tools.
    // See [[Tooler Empty-Mulling and Single-Agent Selection Cause Non-Answers]].
    static final int EMPTY_NO_TOOLS_MAX_RETRIES = 3;

    /**
     * Backwards-compat overload — pickMullingChatModel call is hoisted to
     * the caller (directLlmCall) so observed latency can be recorded in a
     * finally block. Tests + callers that don't need observed-latency
     * still get JIT selection via this overload.
     */
    ToolLoopResult callWithToolLoop(List<ChatMessage> messages) {
        MullingPick pick = pickMullingChatModel(PromptSize.chars(messages, turnSpecs()), CallObservation.KIND_TOOL_TURN);
        try {
            // Legacy/test entry defaults to reasoning behavior, with no raw output.
            // The tooler raw-output contract is opt-in via the 5-arg overload.
            return callWithToolLoop(messages,
                    observed(pick, CallObservation.KIND_TOOL_TURN),
                    pick.serverName(), pick.pickReason(), false, contextLengthOf(pick));
        } finally {
            // v2 release safety: this overload is the test/legacy entry
            // point (the primary directLlmCall hoists pickMullingChatModel
            // for latency capture). Still drop the ticket on every path
            // so callers via this overload don't leak VRAM reservations.
            pick.ticket().ifPresent(callPlanner::releaseTicket);
        }
    }

    /**
     * Call LLM with tool specifications, automatically executing tool calls
     * and feeding results back until the model produces a final text response.
     *
     * Throws {@link ToolCallFailure} when bounded tool retries are exhausted —
     * either the same tool failed again with a repeated call or error text (at
     * least {@link #MAX_SAME_TOOL_FAILURES} failures), failed
     * {@link #MAX_CORRECTING_TOOL_FAILURES} times with new arguments each time, or the
     * loop accumulated {@link #MAX_TOTAL_TOOL_FAILURES} errors total. Bounded
     * retries are essential because the McpClientService.createToolExecutor
     * catches tool exceptions and returns them as {@code {"error": "..."}}
     * JSON; without this bound, the LLM keeps retrying failing tools across
     * all {@code maxIterations} (default 15), producing the "10 minutes of
     * silent heartbeats" failure mode that motivated the failure-signal
     * architecture.
     */
    ToolLoopResult callWithToolLoop(List<ChatMessage> messages,
                                     ChatModel modelForThisCall,
                                     String serverName,
                                     String pickReason,
                                     boolean toolerRawOutput) {
        return callWithToolLoop(messages, modelForThisCall, serverName, pickReason, toolerRawOutput, 0L);
    }

    /**
     * {@link #callWithToolLoop(List, ChatModel, String, String, boolean)} against a
     * server that gives the model {@code contextLength} tokens per request (zero
     * when unknown). Each turn fails with CONTEXT_EXCEEDED instead of sending a
     * prompt the engine would cut.
     */
    ToolLoopResult callWithToolLoop(List<ChatMessage> messages,
                                     ChatModel modelForThisCall,
                                     String serverName,
                                     String pickReason,
                                     boolean toolerRawOutput,
                                     long contextLength) {
        return callWithToolLoop(messages, modelForThisCall, serverName, pickReason, toolerRawOutput,
                contextLength, null);
    }

    /**
     * The tool loop with a {@link ToolCallLedger}: when it is not null, each tool call's result is
     * written as its own workspace object and the contribution carries the description of those
     * objects (see {@link #rawOutputResult} and {@link #filesOf}).
     */
    @SuppressWarnings("java:S107") // the loop's inputs; the ledger is the one optional addition
    ToolLoopResult callWithToolLoop(List<ChatMessage> messages,
                                     ChatModel modelForThisCall,
                                     String serverName,
                                     String pickReason,
                                     boolean toolerRawOutput,
                                     long contextLength,
                                     ToolCallLedger ledger) {
        return callWithToolLoop(messages, modelForThisCall, serverName, pickReason, toolerRawOutput,
                contextLength, ledger, () -> false);
    }

    /**
     * The tool loop of a discussion turn: {@code turnEnded} is asked before each model call and each
     * tool call, and a true answer ends the loop with {@link TurnStoppedException}.
     */
    @SuppressWarnings("java:S107") // the loop's inputs; the ledger and the stop check are the optional ones
    ToolLoopResult callWithToolLoop(List<ChatMessage> messages,
                                     ChatModel modelForThisCall,
                                     String serverName,
                                     String pickReason,
                                     boolean toolerRawOutput,
                                     long contextLength,
                                     ToolCallLedger ledger,
                                     BooleanSupplier turnEnded) {
        refreshTools();
        ToolLoopState state = new ToolLoopState(messages);
        state.ledger = ledger;
        state.turnEnded = turnEnded;
        int maxIterations = properties.model().maxToolIterations();

        // Wall-clock deadline for the entire loop — bounds elapsed time
        // across slow iterations. See MAX_LOOP_WALL_CLOCK_MS for rationale.
        var loopStart = Stopwatch.start();

        for (int i = 0; i < maxIterations; i++) {
            var result = toolLoopIteration(state, modelForThisCall, serverName, pickReason,
                    toolerRawOutput, contextLength, loopStart, i);
            if (result.isPresent()) {
                return withCutOffNote(withSignalText(result.get(), state), state).withTools(state.outcome());
            }
        }

        boolean reported = !toolerHoldsOutput(state, toolerRawOutput)
                && askForClosingReport(state, modelForThisCall, contextLength, loopStart, maxIterations);
        var exhausted = exhaustedIterationsResult(state, maxIterations, toolerRawOutput, reported,
                serverName, pickReason);
        return withCutOffNote(withSignalText(exhausted, state), state).withTools(state.outcome());
    }

    /**
     * The result with what the agent wrote beside its signal calls. Output gathered without a ledger
     * reaches the crew byte for byte, so nothing is put before it; a ledger's description of the files
     * is added after the agent's own words, as after any statement.
     */
    private static ToolLoopResult withSignalText(ToolLoopResult result, ToolLoopState state) {
        String beside = TurnContribution.beside(state.signalTexts);
        boolean rawOutput = result.contributionIsToolOutput();
        if (beside.isEmpty() || (rawOutput && state.ledger == null)) {
            return result;
        }
        return result.carrying(rawOutput ? "" : result.text(), beside);
    }

    /** Keeps the text a reply wrote beside its call of the signal tool: it is part of the contribution. */
    private void keepSignalText(AiMessage reply, ToolLoopState state, SignalScope scope) {
        if (scope == null || reply.toolExecutionRequests().stream().noneMatch(r -> scope.handles(r.name()))) {
            return;
        }
        String said = TurnContribution.carried(reply.text());
        // Only the instructions repeated whole are dropped: a report that quotes them is still a report.
        if (said.isEmpty() || TurnContribution.sameText(said, loadSystemPrompt())) {
            return;
        }
        state.signalTexts.add(state.replyCut ? said + "\n\n" + cutNote() : said);
    }

    /** The line that says a reply ended at the token limit. */
    private String cutNote() {
        return PromptFiles.render(BLOCKS_FILE, "reply-cut",
                Map.of(LIMIT_KEY, String.valueOf(properties.model().maxTokens())));
    }

    /**
     * A finding that stands on the calls that succeeded says which tool was cut off and why, so the
     * table sees the gap. A tooler's raw output reaches the crew unchanged and already holds the
     * failed call's error, so it gets no note.
     */
    private static ToolLoopResult withCutOffNote(ToolLoopResult result, ToolLoopState state) {
        if (state.cutOffTools.isEmpty() || result.contributionIsToolOutput()
                || TurnContribution.join(result.beside(), result.text()).isBlank()) {
            return result;
        }
        var note = new StringBuilder("\n\nNote: ");
        state.cutOffTools.forEach((tool, error) -> note.append(PromptFiles.render(BLOCKS_FILE, "cut-off-tool",
                Map.of("tool", tool, "error", truncate(error, MAX_GATHER_ERROR_CHARS)))).append("; "));
        note.append(PromptFiles.section(BLOCKS_FILE, "cut-off-rest"));
        String noted = result.text().isBlank() ? note.toString().strip() : result.text() + note;
        return result.carrying(noted, result.beside());
    }

    /**
     * One iteration of the tool loop; empty when the loop goes on to the next iteration,
     * the loop's result when this iteration ends it.
     */
    @SuppressWarnings("java:S107") // the loop's inputs, passed through unchanged
    private Optional<ToolLoopResult> toolLoopIteration(ToolLoopState state, ChatModel modelForThisCall,
                                                                  String serverName, String pickReason,
                                                                  boolean toolerRawOutput, long contextLength,
                                                                  Stopwatch loopStart, int i) {
        // Wall-clock check FIRST in the iteration so the bound is
        // enforced even when LLM/tool calls are slow but non-erroring.
        // The check is BEFORE the LLM call so we never start a fresh
        // 120s-timeout call that would push past the deadline.
        state.stopIfEnded();
        checkLoopDeadline(loopStart, i);
        var gathered = contributionWhenContextIsFull(state, contextLength, i, toolerRawOutput,
                serverName, pickReason);
        if (gathered.isPresent()) {
            return gathered;
        }

        AiMessage aiMessage;
        try {
            var offered = loopSpecs();
            contextMeter.toolsOffered(offered); // the agent's tools; the closing call's none is not recorded
            aiMessage = invokeModelForLoop(modelForThisCall, state, contextLength, offered);
        } catch (RuntimeException e) {
            var posted = toolerPostsAfterRejection(e, state, contextLength, toolerRawOutput,
                    serverName, pickReason);
            if (posted.isPresent()) {
                return posted;
            }
            if (recoversFromRejection(e, state, contextLength, toolerRawOutput)) {
                return Optional.empty();
            }
            throw e;
        }

        // If no tool calls, decide the final text (or retry an empty turn).
        if (!aiMessage.hasToolExecutionRequests()) {
            // empty when the turn was empty: retry budget consumed, loop again
            return resolveNoToolResult(aiMessage, state, toolerRawOutput, serverName, pickReason);
        }

        executeToolCalls(aiMessage, state, contextLength, toolerRawOutput);
        if (toolerStopsAfterRefusedRepeat(state, toolerRawOutput)) {
            throwIfEveryToolFailed(state);
            log.info("agent {}: a tool call repeated with the same arguments; contributing the tool output "
                    + "gathered in {} iterations", properties.agentName(), i + 1);
            return Optional.of(rawOutputResult(state, serverName, pickReason));
        }
        return Optional.empty();
    }

    /** Throw LOOP_TIME_EXCEEDED when the wall-clock deadline has passed. */
    private static void checkLoopDeadline(Stopwatch loopStart, int iteration) {
        if (loopStart.passed(MAX_LOOP_WALL_CLOCK_MS)) {
            long elapsed = loopStart.elapsedMs();
            throw new ToolCallFailure(
                    ToolCallFailure.FailureType.LOOP_TIME_EXCEEDED,
                    null, null, iteration,
                    "Tool loop exceeded wall-clock deadline at iteration "
                            + iteration + " (elapsed " + elapsed + "ms, cap "
                            + MAX_LOOP_WALL_CLOCK_MS + "ms)");
        }
    }

    /**
     * Decide what happens when the next prompt would not fit the server's
     * context; empty when it fits (or the context is unknown) and the loop goes on.
     * The engine cuts an oversized prompt without an error, dropping the oldest
     * messages (the question among them), so the prompt is never sent. A tooler
     * whose tools already ran stops here with the raw output it gathered: that
     * output is its contribution, and another model turn would add nothing to it;
     * when every tool call failed, the gather failed (GATHER_FAILED) rather than
     * posting error text as data. Any other agent needs the question in the
     * next turn, so it fails visibly with CONTEXT_EXCEEDED. A tooler already holding output
     * stops earlier, once less than the reply reserve is left: its stand-ins for large results
     * keep each result small, so the window fills with them rather than with one big result.
     */
    private java.util.Optional<ToolLoopResult> contributionWhenContextIsFull(
            ToolLoopState state, long contextLength, int iteration, boolean toolerRawOutput,
            String serverName, String pickReason) {
        if (contextLength <= 0) {
            return java.util.Optional.empty();
        }
        long next = PromptSize.nextPromptTokens(state.allMessages, loopSpecs(),
                state.lastPromptTokens, state.lastReplyTokens, state.messagesAtLastCall, charsPerToken);
        boolean holdsOutput = toolerHoldsOutput(state, toolerRawOutput);
        long reserve = holdsOutput ? ToolResultBudget.replyReserve(contextLength) : 0;
        if (contextLength - next >= reserve) {
            return java.util.Optional.empty();
        }
        if (holdsOutput) {
            return java.util.Optional.of(toolerPostsWhatItGathered(state, contextLength, next,
                    serverName, pickReason));
        }
        if (compactedToFit(state, contextLength, next)) {
            return java.util.Optional.empty();
        }
        throw new ToolCallFailure(ToolCallFailure.FailureType.CONTEXT_EXCEEDED,
                null, null, iteration,
                "The next prompt (~" + next + " tokens) exceeds the " + contextLength
                        + "-token context window of the chosen server at iteration " + iteration);
    }

    /**
     * An agent that reads its tool results replaces its largest earlier results with a short note
     * so the next prompt fits, instead of failing. True when the prompt now fits the window.
     */
    private boolean compactedToFit(ToolLoopState state, long contextLength, long next) {
        int replaced = shrinkPromptToWindow(state, contextLength, next);
        if (replaced == 0) {
            return false;
        }
        log.info("agent {}: the next prompt (~{} tokens) did not fit the {}-token context; replaced {} earlier tool "
                + "result(s) with a note that they were removed", properties.agentName(), next, contextLength, replaced);
        return ToolResultCompaction.estimate(state.allMessages, loopSpecs(), charsPerToken)
                < contextLength - ToolResultBudget.replyReserve(contextLength);
    }

    /**
     * Replace the largest earlier tool results with a note until the estimated prompt fits the
     * window less the reply reserve, and return how many were replaced. {@code actualTokens} is
     * the prompt size the engine reported (or the loop's best count); when it is above the
     * estimate, the target shrinks by the same share, so a prompt the estimate undercounts is cut
     * further. The next turn is estimated afresh, since the engine's last report no longer applies.
     */
    private int shrinkPromptToWindow(ToolLoopState state, long window, long actualTokens) {
        var specs = loopSpecs();
        long estimate = ToolResultCompaction.estimate(state.allMessages, specs, charsPerToken);
        double missed = actualTokens > estimate ? (double) estimate / actualTokens : 1.0;
        long target = (long) ((window - ToolResultBudget.replyReserve(window)) * missed);
        int replaced = ToolResultCompaction.compact(state.allMessages, specs, target, charsPerToken);
        if (replaced > 0) {
            state.lastPromptTokens = 0;
        }
        return replaced;
    }

    /**
     * The server rejected the prompt although the estimate said it fit, and the agent reads its own
     * tool results: the miss teaches the ratio, the largest earlier results are replaced with a note
     * (cut further by whatever share the corrected estimate is still short of the server's count), and the turn is tried again. At most
     * {@link #MAX_REJECTION_RECOVERIES} times per loop; false when nothing can be replaced.
     */
    private boolean recoversFromRejection(RuntimeException error, ToolLoopState state, long contextLength,
                                          boolean toolerRawOutput) {
        if (toolerRawOutput || !ContextRejection.isCausedBy(error)
                || state.rejectionRecoveries >= MAX_REJECTION_RECOVERIES) {
            return false;
        }
        long window = contextLength > 0 ? contextLength : ContextRejection.reportedLimit(error).orElse(0);
        if (window <= 0) {
            return false;
        }
        long reported = ContextRejection.reportedPromptTokens(error).orElse(0);
        int replaced = shrinkPromptToWindow(state, window, reported);
        if (replaced == 0) {
            return false;
        }
        state.rejectionRecoveries++;
        log.info("agent {}: the server rejected a prompt of at least {} tokens (window {}); replaced {} "
                + "earlier tool result(s) with a note and tries the turn again", properties.agentName(), reported,
                window, replaced);
        return true;
    }

    /**
     * The model server rejected the prompt as larger than its context window although the estimate
     * said it fit. The miss teaches the ratio: the server's reported prompt size against the
     * characters sent. A tooler that already holds output posts it (GATHER_FAILED when every call
     * failed); empty for any other agent or error, which keep the failure the caller rethrows.
     */
    private java.util.Optional<ToolLoopResult> toolerPostsAfterRejection(
            RuntimeException error, ToolLoopState state, long contextLength, boolean toolerRawOutput,
            String serverName, String pickReason) {
        if (!ContextRejection.isCausedBy(error)) {
            return java.util.Optional.empty();
        }
        var specs = loopSpecs();
        long estimate = PromptSize.nextPromptTokens(state.allMessages, specs, state.lastPromptTokens,
                state.lastReplyTokens, state.messagesAtLastCall, charsPerToken);
        ContextRejection.reportedPromptTokens(error).ifPresent(
                tokens -> charsPerToken.observe(PromptSize.estimateChars(state.allMessages, specs), tokens));
        if (!toolerHoldsOutput(state, toolerRawOutput)) {
            return java.util.Optional.empty();
        }
        throwIfEveryToolFailed(state);
        log.info("agent {}: the server rejected the prompt as too long (reported limit {} tokens, reported "
                + "prompt {} tokens, configured window {}) but the estimate was ~{} tokens; posting the {} chars "
                + "gathered by {} tool calls as the contribution", properties.agentName(),
                ContextRejection.reportedLimit(error).orElse(-1),
                ContextRejection.reportedPromptTokens(error).orElse(-1),
                contextLength, estimate, state.outputChars(), state.toolCalls);
        return java.util.Optional.of(rawOutputResult(state, serverName, pickReason));
    }

    // Visible for testing
    /** This agent's learned characters per token. */
    double learnedCharsPerToken() {
        return charsPerToken.ratio();
    }

    /** A tooler that already holds raw tool output: its contribution is complete as it stands. */
    private static boolean toolerHoldsOutput(ToolLoopState state, boolean toolerRawOutput) {
        return toolerRawOutput && state.toolsExecuted && state.outputChars() > 0;
    }

    /**
     * Stop a tooler whose window has no room for another model turn (less than the reply reserve
     * left, or none at all) and post what it gathered; GATHER_FAILED when every call failed.
     */
    private ToolLoopResult toolerPostsWhatItGathered(ToolLoopState state, long contextLength, long next,
            String serverName, String pickReason) {
        throwIfEveryToolFailed(state);
        log.info("agent {}: the next prompt (~{} tokens) leaves less than the {}-token reply reserve of the "
                + "{}-token context; stopping with {} tool calls and {} chars of output as the contribution",
                properties.agentName(), next, ToolResultBudget.replyReserve(contextLength), contextLength,
                state.toolCalls, state.outputChars());
        return rawOutputResult(state, serverName, pickReason);
    }

    /**
     * The context window, in tokens, the picked server gives the picked model;
     * zero when the pick is static or the server publishes no context.
     */
    private long contextLengthOf(MullingPick pick) {
        if (serverSelector == null || pick.serverName().isEmpty()) {
            return 0L;
        }
        return serverSelector.readState().stream()
                .filter(p -> p.name().equals(pick.serverName()))
                .mapToLong(p -> p.contextLengthFor(pick.modelName()))
                .findFirst().orElse(0L);
    }

    /**
     * Run one model turn: send the accumulated messages (with tool specs when
     * any exist), accumulate token usage, append the reply to the message list,
     * and return it.
     */
    private AiMessage invokeModelForLoop(ChatModel modelForThisCall, ToolLoopState state, long contextLength,
                                         List<ToolSpecification> toolSpecList) {
        ChatResponse response;
        long sentChars = PromptSize.estimateChars(state.allMessages, toolSpecList);
        if (toolSpecList.isEmpty()) {
            response = modelForThisCall.chat(dev.langchain4j.model.chat.request.ChatRequest.builder()
                    .messages(state.allMessages)
                    .build());
        } else {
            response = modelForThisCall.chat(dev.langchain4j.model.chat.request.ChatRequest.builder()
                    .messages(state.allMessages)
                    .toolSpecifications(toolSpecList)
                    .build());
        }
        var usage = response.tokenUsage();
        if (usage != null) {
            state.totalInput += usage.inputTokenCount() == null ? 0 : usage.inputTokenCount();
            state.totalOutput += usage.outputTokenCount() == null ? 0 : usage.outputTokenCount();
            charsPerToken.observe(sentChars, usage.inputTokenCount() == null ? 0 : usage.inputTokenCount());
        }
        reportPromptTokens(state, toolSpecList, contextLength, usage);
        var aiMessage = response.aiMessage();
        state.allMessages.add(aiMessage);
        state.recordTurn(usage);
        state.replyCut = dev.langchain4j.model.output.FinishReason.LENGTH == response.finishReason();
        if (state.replyCut) {
            log.warn("agent {}: the reply was cut at its limit of {} tokens", properties.agentName(),
                    properties.model().maxTokens());
        }
        return aiMessage;
    }

    /**
     * One log line and one metric per model call: where the prompt's tokens went, beside the
     * prompt size the engine reported. A window overflow is then readable from one line.
     */
    private void reportPromptTokens(ToolLoopState state, List<ToolSpecification> specs, long contextLength,
                                    dev.langchain4j.model.output.TokenUsage usage) {
        state.modelCalls++;
        long reported = usage == null || usage.inputTokenCount() == null ? 0 : usage.inputTokenCount();
        // The reply is not in state.allMessages yet, so the report describes the prompt that was sent.
        var report = PromptReport.of(state.allMessages, specs, charsPerToken);
        log.info(report.line(properties.agentName(), state.modelCalls, contextLength, reported));
        report.recordTotals(reported);
    }

    /**
     * Decide the result of a no-tool-call turn. Returns a present result to
     * terminate the loop, or empty to signal a retry (an empty turn within the
     * retry budget — the caller continues the loop).
     *
     * Tooler contract (ONLY when toolerRawOutput): if tools ran, the contribution
     * IS the raw tool output regardless of any prose, because inspecting it is the
     * Analyst's job and synthesis the Coordinator's. For any non-tooler that called
     * tools (fitness judge, analyst, coordinator-direct) we return its reasoned
     * TEXT instead - dumping the raw tool result here is the regression that zeroed
     * the deferred judge.
     */
    private java.util.Optional<ToolLoopResult> resolveNoToolResult(
            AiMessage aiMessage, ToolLoopState state, boolean toolerRawOutput,
            String serverName, String pickReason) {
        if (toolerRawOutput && state.toolsExecuted) {
            return java.util.Optional.of(toolerRawOutputResult(aiMessage, state, serverName, pickReason));
        }
        // No raw-output contract (or no tools ran): this agent reasons to its own answer.
        return resolveReasonedText(aiMessage, state, serverName, pickReason);
    }

    /**
     * The contribution of a tooler whose tools ran (raw-output contract). The
     * tooler's NO_DATA declaration raises GATHER_FAILED, a TOOL_GAP declaration is
     * kept as the contribution, and anything else leads with the tooler's own statement of what it
     * found (when it stores its results and wrote one), then the descriptions of its files; without
     * a statement, or without a store, it returns the raw tool output.
     */
    private ToolLoopResult toolerRawOutputResult(AiMessage aiMessage, ToolLoopState state,
                                                 String serverName, String pickReason) {
        // The tooler's OWN judgment of its gather overrides the raw-output
        // contract, so a tool error is never laundered into findings:
        //  - NO_DATA  -> its tools errored / returned nothing usable: a FAILED
        //               gather, raised as a first-class failure signal (not
        //               error-text-as-data). Distinct from an honest empty
        //               result, which the tooler reports as a real "none".
        //  - TOOL_GAP -> it lacks the needed tool TYPE: keep it as the
        //               contribution so the coordinator routes it to concern /
        //               gap detection / onboarding (load-bearing, do not reroute).
        // Otherwise the tooler's statement of what it found leads, then the descriptions of its files:
        // with no statement (or no store) the raw tool output IS the contribution (the data path).
        String finalText = aiMessage.text() == null ? "" : aiMessage.text().strip();
        if (declaresGatherFailed(finalText)) {
            throw new ToolCallFailure(ToolCallFailure.FailureType.GATHER_FAILED,
                    null, null, 0, gatherFailedReason(finalText));
        }
        // Case-sensitive on purpose: the contribution flows verbatim to
        // DiscussionSubscriber's classifier, which also matches "TOOL_GAP:"
        // exactly - so the two ends stay in lockstep.
        if (finalText.startsWith("TOOL_GAP:")) {
            return new ToolLoopResult(finalText, state.modelText(), false,
                    state.totalInput, state.totalOutput, serverName, pickReason);
        }
        throwIfEveryToolFailed(state);
        if (state.ledger != null && !finalText.isEmpty() && !isInstructionEcho(finalText, loadSystemPrompt())) {
            // The tooler saw its results (a table by its leading columns, see TablePreview) and wrote what
            // it found: that statement leads, and the descriptions of its files follow (see filesOf).
            return new ToolLoopResult(state.replyCut ? cutReply(finalText, state) : finalText, state.modelText(), false,
                    state.totalInput, state.totalOutput, serverName, pickReason);
        }
        return rawOutputResult(state, serverName, pickReason);
    }

    /**
     * A tooler whose every tool result was an error has no findings: raise
     * GATHER_FAILED, carrying each failed tool and its error text, rather than posting
     * the errors as data. A mix of good and failed results does not raise; the failed
     * sections stay in the posted output.
     */
    private static void throwIfEveryToolFailed(ToolLoopState state) {
        if (!state.everyToolFailed()) {
            return;
        }
        String reason = "every tool call failed, so there is no data: "
                + truncate(String.join("; ", state.failedCalls), MAX_GATHER_FAILED_REASON_CHARS);
        throw new ToolCallFailure(ToolCallFailure.FailureType.GATHER_FAILED,
                String.join(",", new java.util.LinkedHashSet<>(state.failedTools)),
                state.lastFailedResult, state.failedCalls.size(), reason);
    }

    /**
     * The contribution of an agent that reasons to its own answer: its prose, with
     * one retry (empty Optional) for a flaky empty turn and an echo guard so it never
     * publishes its own instruction prompt as the answer.
     */
    private java.util.Optional<ToolLoopResult> resolveReasonedText(AiMessage aiMessage, ToolLoopState state,
                                                                   String serverName, String pickReason) {
        String text = aiMessage.text() != null ? aiMessage.text() : "";
        if (text.isEmpty() && state.signalTexts.isEmpty()
                && state.emptyNoToolsRetries < EMPTY_NO_TOOLS_MAX_RETRIES) {
            state.emptyNoToolsRetries++;
            state.allMessages.remove(state.allMessages.size() - 1); // discard the empty aiMessage
            log.info("retry-on-empty (no tools) for agent {}: empty turn, retry {}/{}",
                    properties.agentName(), state.emptyNoToolsRetries, EMPTY_NO_TOOLS_MAX_RETRIES);
            return java.util.Optional.empty();
        }
        if (state.replyCut) {
            text = cutReply(text, state);
        }
        if (isInstructionEcho(text, loadSystemPrompt())) {
            log.info("agent {} echoed an instruction instead of answering - dropping to stand_aside",
                    properties.agentName());
            text = "";
        }
        return java.util.Optional.of(new ToolLoopResult(text, state.modelText(), false,
                state.totalInput, state.totalOutput, serverName, pickReason));
    }

    /**
     * A reply that ended at the token limit says so, so nobody reads half a finding as a whole one. One
     * that held no answer yet, or only the start of its reasoning, is a failure, never an agent with
     * nothing to say. A verdict the agent already recorded with the signal tool stands.
     */
    private String cutReply(String text, ToolLoopState state) {
        String limit = String.valueOf(properties.model().maxTokens());
        if (holdsNoAnswer(text)) {
            var scope = SignalScope.current();
            if (!state.signalTexts.isEmpty() || (scope != null && scope.call().isPresent())) {
                return "";
            }
            throw new ToolCallFailure(ToolCallFailure.FailureType.REPLY_CUT, null, null, state.modelCalls,
                    PromptFiles.render(BLOCKS_FILE, "reply-cut-empty", Map.of(LIMIT_KEY, limit)));
        }
        return text + "\n\n" + cutNote();
    }

    /** True when a cut reply is blank, or is reasoning the limit ended before the answer began. */
    private static boolean holdsNoAnswer(String text) {
        String answer = TurnContribution.THINK_BLOCK.matcher(text).replaceAll("").strip();
        return answer.isEmpty() || answer.toLowerCase(java.util.Locale.ROOT).startsWith("<think>");
    }

    /**
     * A tooler declares a FAILED gather when its final answer is the NO_DATA
     * sentinel (optionally with a ": reason"): its tools errored or returned no
     * usable data, so it has no findings. The prompt tells toolers to emit this
     * instead of posting tool-error text as data. Distinct from an honest empty
     * result (reported as a real "none") and from TOOL_GAP (a missing tool). Think
     * blocks are stripped first so a reasoning model's mention does not false-match.
     */
    private static boolean declaresGatherFailed(String text) {
        if (text == null) {
            return false;
        }
        // Exact sentinel only (bare NO_DATA, or "NO_DATA: reason") - never a
        // "NO_DATA ..." prefix, which would swallow a real finding that merely
        // opens with the token (e.g. "NO_DATA was the only clean signal, so ...").
        String answer = normalizeAnswer(text);
        return answer.equals("NO_DATA") || answer.startsWith("NO_DATA:");
    }

    /** Strip a reasoning model's &lt;think&gt; block and normalize, so a sentinel check
     *  sees only the agent's actual answer (shared by the NO_DATA / gap checks). */
    private static String normalizeAnswer(String text) {
        return TurnContribution.THINK_BLOCK.matcher(text == null ? "" : text).replaceAll(" ").strip()
                .toUpperCase(java.util.Locale.ROOT);
    }

    /** The one-line reason a tooler gave after the NO_DATA sentinel, for the failure
     *  signal's message; a generic note when it gave none. */
    private static String gatherFailedReason(String text) {
        String t = TurnContribution.THINK_BLOCK.matcher(text == null ? "" : text).replaceAll(" ").strip();
        int colon = t.indexOf(':');
        String reason = colon >= 0 ? t.substring(colon + 1).strip() : "";
        return reason.isEmpty()
                ? "tooler could not gather usable data (its tools errored or returned nothing)"
                : reason;
    }

    /**
     * Execute every tool call in the turn, accumulating output and enforcing failure caps.
     * A call that already ran twice with the same arguments is refused. A result too large
     * for the room left in the context window is shown to the model as a stand-in (a tooler,
     * whose full result still goes to the crew) or as an error asking for less (any other agent).
     */
    private void executeToolCalls(AiMessage aiMessage, ToolLoopState state, long contextLength,
                                  boolean toolerRawOutput) {
        long promptTokens = contextLength <= 0 ? 0 : PromptSize.nextPromptTokens(state.allMessages,
                loopSpecs(), state.lastPromptTokens, state.lastReplyTokens, state.messagesAtLastCall,
                charsPerToken);
        var budget = new ToolResultBudget(contextLength, promptTokens, charsPerToken);
        var signalScope = SignalScope.current();
        keepSignalText(aiMessage, state, signalScope);
        for (var toolRequest : aiMessage.toolExecutionRequests()) {
            state.stopIfEnded();
            if (signalScope != null && signalScope.handles(toolRequest.name())) {
                recordSignalCall(toolRequest, state, signalScope);
            } else if (state.cutOffTools.containsKey(toolRequest.name())) {
                refuseCutOffTool(toolRequest, state);
            } else if (state.repeatGuard.refuses(toolRequest.name(), toolRequest.arguments())) {
                refuseRepeatedCall(toolRequest, state, toolerRawOutput);
            } else {
                executeToolCall(toolRequest, state, budget, toolerRawOutput, contextLength);
            }
        }
    }

    /**
     * The agent recorded its verdict: the call is answered here and is not a tool call of the
     * agent's work, so it is not stored, counted, or part of a tooler's output.
     */
    private void recordSignalCall(dev.langchain4j.agent.tool.ToolExecutionRequest toolRequest, ToolLoopState state,
                                  SignalScope scope) {
        String answer = scope.handle(toolRequest.arguments());
        state.allMessages.add(new ToolExecutionResultMessage(toolRequest.id(), toolRequest.name(), answer));
        log.info("agent {}: signal tool called: {}", properties.agentName(),
                scope.call().map(c -> c.kind()).orElse("(not recorded)"));
    }

    private void executeToolCall(dev.langchain4j.agent.tool.ToolExecutionRequest toolRequest, ToolLoopState state,
                                 ToolResultBudget budget, boolean toolerRawOutput, long contextLength) {
        var executor = findExecutor(toolRequest.name());
        Instant started = Instant.now();
        long startNanos = System.nanoTime();
        String raw = executor == null
                ? ToolResultBudget.errorJson("Unknown tool: " + toolRequest.name())
                : storedForRecheck(toolRequest, state).orElseGet(() -> tracedToolCall(executor, toolRequest));
        String artifactKey = storeCall(state, toolRequest, started, (System.nanoTime() - startNanos) / 1_000_000, raw);
        boolean posted = isPosted(state, artifactKey);
        var admitted = budget.admit(toolRequest.name(), raw, toolerRawOutput, artifactKey, posted);
        ReadingScope.note(toolRequest.name(), toolRequest.arguments(), admitted.replaced() || isGatherErrorResult(raw));
        // Only a tooler's results are kept for the crew; another agent reports what it read.
        noteUnread(state, toolRequest.name(), toolerRawOutput, artifactKey, raw);
        state.allMessages.add(new ToolExecutionResultMessage(
                toolRequest.id(), toolRequest.name(), admitted.text()));
        state.toolsExecuted = true;
        state.toolCalls++;
        if (admitted.replaced()) {
            log.info("agent {}: tool '{}' result (~{} tokens) does not fit the {} tokens left of the {}-token "
                    + "context; the model sees {}", properties.agentName(), toolRequest.name(),
                    admitted.resultTokens(), admitted.roomTokens(), contextLength,
                    toolerRawOutput ? "a stand-in" : "an error asking for less");
        }
        // Without a workspace a tooler's contribution is the full result, whatever its model was shown. Any other
        // agent has only what its model saw, so a replaced result counts as an error there.
        String kept = toolerRawOutput ? raw : admitted.text();
        if (admitted.replaced() && !toolerRawOutput) {
            appendToolOutput(state, toolRequest.name(), kept);
            state.recordGatherResult(toolRequest.name(), kept);
            return;
        }
        appendToolOutput(state, toolRequest.name(), kept);
        state.recordGatherResult(toolRequest.name(), raw);
        recordToolFailure(toolRequest.name(), toolRequest.arguments(), raw, false, state);
    }

    /** True when the discussion holds the result stored under {@code artifactKey} whole. */
    private static boolean isPosted(ToolLoopState state, String artifactKey) {
        return artifactKey != null && state.ledger.posted(artifactKey);
    }

    /** True when the result is stored under {@code artifactKey} and only there. */
    private static boolean isUnpostedStore(ToolLoopState state, String artifactKey) {
        return artifactKey != null && !isPosted(state, artifactKey);
    }

    /**
     * Records a result as unread when the discussion does not hold it: a tooler's result
     * ({@code keptForTheCrew}) stored under {@code artifactKey} and not posted whole, whether its own model
     * saw it whole or a stand-in. An error is not a result, and what a workspace read tool returns is a
     * reading, not a result to read.
     */
    private static void noteUnread(ToolLoopState state, String toolName, boolean keptForTheCrew,
                                   String artifactKey, String raw) {
        if (!keptForTheCrew || !isUnpostedStore(state, artifactKey)) {
            return;
        }
        if (WorkspaceTools.readsData(toolName) || isGatherErrorResult(raw)) {
            return;
        }
        state.unread.add(new UnreadResult(state.ledger.shortKey(artifactKey), toolName,
                raw.getBytes(StandardCharsets.UTF_8).length, ToolResultShape.of(raw).rows()));
    }

    /**
     * On a recheck turn, the stored result of this agent's earlier call with the same tool and the same
     * arguments in the thread, so it is re-read and the tool is not called again. Empty on any other turn,
     * for a call with new arguments, and when the stored result is missing or expired: the tool then runs.
     */
    private Optional<String> storedForRecheck(dev.langchain4j.agent.tool.ToolExecutionRequest request,
                                              ToolLoopState state) {
        if (!RecheckScope.active() || state.ledger == null) {
            return Optional.empty();
        }
        var stored = state.ledger.storedResult(request.name(), request.arguments());
        stored.ifPresentOrElse(
                r -> log.info("agent {}: recheck re-reads the stored result of '{}' ({} chars) instead of calling it again",
                        properties.agentName(), request.name(), r.length()),
                () -> log.info("agent {}: recheck has no stored result of '{}' with these arguments; calling it",
                        properties.agentName(), request.name()));
        return stored;
    }

    /** Runs one tool call inside an {@code execute_tool <name>} span, a child of the turn's span. */
    private static String tracedToolCall(ToolExecutor executor, dev.langchain4j.agent.tool.ToolExecutionRequest request) {
        var span = AgentTrace.startToolCall(request.name(), request.id(), request.arguments());
        String result = null;
        Throwable failure = null;
        try (var ignored = span.makeCurrent()) {
            result = executor.execute(request, null);
            return result;
        } catch (RuntimeException e) {
            failure = e;
            throw e;
        } finally {
            AgentTrace.endToolCall(span, result, failure);
        }
    }

    /**
     * Write one call's result as its own workspace object when the loop has a ledger. Returns the
     * object key, or null when there is no ledger or the write failed.
     */
    private static String storeCall(ToolLoopState state, dev.langchain4j.agent.tool.ToolExecutionRequest request,
                                    Instant started, long durationMs, String raw) {
        if (state.ledger == null) {
            return null;
        }
        var call = new ToolCallLedger.Call(request.name(), request.id(), request.arguments(), started, durationMs);
        return state.ledger.recordCall(call, raw, isGatherErrorResult(raw), MAX_TOOL_RESULT_CHARS);
    }

    /**
     * Accumulate one result as the tooler's contribution, capped so a pathological response stays
     * bounded. Only a loop with no workspace ledger (no discussion thread) gathers text; with a
     * ledger the contribution is the description of the stored files.
     */
    private static void appendToolOutput(ToolLoopState state, String toolName, String text) {
        if (state.ledger != null) {
            return;
        }
        state.toolOutput.append("[").append(toolName).append("]\n")
                .append(truncate(text, MAX_TOOL_RESULT_CHARS)).append("\n\n");
    }

    /**
     * Answer an identical repeat with an error. A tooler only notes the refusal (it then stops
     * gathering and posts what it has, so the refusal is not data and not a tool failure). Any
     * other agent counts it as a failed call, so a model that keeps repeating fails visibly.
     */
    private void refuseRepeatedCall(dev.langchain4j.agent.tool.ToolExecutionRequest toolRequest,
                                    ToolLoopState state, boolean toolerRawOutput) {
        String refusal = ToolCallRepeatGuard.refusal(toolRequest.name());
        state.allMessages.add(new ToolExecutionResultMessage(toolRequest.id(), toolRequest.name(), refusal));
        state.repeatRefused = true;
        log.info("agent {}: tool '{}' called again with the same arguments; refused",
                properties.agentName(), toolRequest.name());
        if (!toolerRawOutput) {
            state.toolCalls++;
            state.recordGatherResult(toolRequest.name(), refusal);
            recordToolFailure(toolRequest.name(), toolRequest.arguments(), refusal, true, state);
        }
    }

    /**
     * Answer a call to a tool that was cut off for this turn. The answer is not a tool call of the
     * agent's work: it is not counted, stored or a failure, so the calls that succeeded keep standing.
     */
    private void refuseCutOffTool(dev.langchain4j.agent.tool.ToolExecutionRequest toolRequest,
                                  ToolLoopState state) {
        String refusal = ToolResultBudget.errorJson(PromptFiles.render(ToolResultBudget.FILE, "cut-off",
                java.util.Map.of("tool", toolRequest.name())));
        state.allMessages.add(new ToolExecutionResultMessage(toolRequest.id(), toolRequest.name(), refusal));
        log.info("agent {}: tool '{}' is cut off for this turn; call refused", properties.agentName(),
                toolRequest.name());
    }

    /** A tooler with output in hand stops gathering once its model repeats an identical call. */
    private static boolean toolerStopsAfterRefusedRepeat(ToolLoopState state, boolean toolerRawOutput) {
        return toolerRawOutput && state.repeatRefused && state.outputChars() > 0;
    }

    /**
     * Track a tool failure when the result is a structured error wrapper, and
     * throw ToolCallFailure once a per-tool or cluster-wide cap is reached.
     * McpClientService wraps every exception as {"error": "..."} so failures are
     * detected by content, not checked exceptions.
     */
    private void recordToolFailure(String toolName, String arguments, String result, boolean knownRepeat,
                                   ToolLoopState state) {
        if (!isToolErrorResult(result)) {
            return;
        }
        var tracker = state.perToolFailures.computeIfAbsent(toolName,
                t -> new ToolFailureTracker(MAX_SAME_TOOL_FAILURES, MAX_CORRECTING_TOOL_FAILURES));
        var verdict = tracker.recordFailure(arguments, result, knownRepeat);
        int count = tracker.failures();
        state.totalToolFailures++;
        log.info("Tool '{}' returned error ({} times in this loop, {} total, {}, {})",
                toolName, count, state.totalToolFailures, verdict, LogContent.size(result));
        LogContent.debug(log, "Tool '{}' error: {}", toolName, truncateErrorForLog(result));
        boolean capReached = verdict != ToolFailureTracker.Verdict.CONTINUE
                || state.totalToolFailures >= MAX_TOTAL_TOOL_FAILURES;
        if (capReached && state.hasSuccessfulCall()) {
            state.cutOffTools.put(toolName, truncateErrorForLog(result));
            log.info("agent {}: tool '{}' is cut off for the rest of this turn ({}); the calls that "
                    + "succeeded stand", properties.agentName(), toolName, verdict);
            return;
        }
        if (verdict != ToolFailureTracker.Verdict.CONTINUE) {
            throw new ToolCallFailure(
                    ToolCallFailure.FailureType.SAME_TOOL_REPEATED,
                    toolName, result, count,
                    "Tool '" + toolName + "' failed " + count + " times in this evaluation ("
                            + (verdict == ToolFailureTracker.Verdict.STUCK
                                    ? "same call or error repeated" : "corrections exhausted") + ")"
                            + lastErrorSuffix(objectMapper, result));
        }
        if (state.totalToolFailures >= MAX_TOTAL_TOOL_FAILURES) {
            throw new ToolCallFailure(
                    ToolCallFailure.FailureType.TOO_MANY_TOOL_FAILURES,
                    toolName, result, state.totalToolFailures,
                    "Tool loop accumulated " + state.totalToolFailures
                            + " tool failures across "
                            + state.perToolFailures.size() + " distinct tools");
        }
    }

    /**
     * A tooler's contribution, with the loop's token totals: the description of the files its tool
     * calls stored, or, when the loop has no workspace (no discussion thread), the output it gathered.
     */
    private static ToolLoopResult rawOutputResult(ToolLoopState state, String serverName, String pickReason) {
        String contribution = state.ledger != null
                ? state.ledger.manifest() : state.toolOutput.toString().strip();
        return new ToolLoopResult(contribution, state.modelText(), true,
                state.totalInput, state.totalOutput, serverName, pickReason);
    }

    /**
     * Build the result when the loop exhausts its iteration budget. If a tooler
     * gathered raw output, post it as the contribution (the Analyst/Coordinator
     * turn it into an answer) rather than failing outright; otherwise throw
     * ITERATIONS_EXHAUSTED.
     */
    private ToolLoopResult exhaustedIterationsResult(ToolLoopState state, int maxIterations,
            boolean toolerRawOutput, boolean reported, String serverName, String pickReason) {
        if (toolerHoldsOutput(state, toolerRawOutput)) {
            log.info("iterations-exhausted for tooler {}: posting {} chars of raw tool output as the contribution",
                    properties.agentName(), state.outputChars());
            throwIfEveryToolFailed(state);
            return rawOutputResult(state, serverName, pickReason);
        }
        log.warn("Tool loop exceeded max iterations for agent {} (no tool output gathered)", properties.agentName());
        throw new ToolCallFailure(
                ToolCallFailure.FailureType.ITERATIONS_EXHAUSTED,
                null, null, maxIterations,
                "Did not finish within its turn limit of " + maxIterations
                        + " tool-loop iterations; this is not a final answer.",
                unfinishedWork(state), reported);
    }

    /**
     * Asks a turn that used its last tool iteration to report what it found: one more model call that
     * offers no tool, so no more work is done. True when the reply holds text, which the failure then
     * carries. A call that cannot be made or fails leaves the failure as it was.
     */
    private boolean askForClosingReport(ToolLoopState state, ChatModel modelForThisCall, long contextLength,
                                        Stopwatch loopStart, int iterations) {
        state.stopIfEnded();
        try {
            checkLoopDeadline(loopStart, iterations);
            state.allMessages.add(new UserMessage(PromptFiles.section(BLOCKS_FILE, "turn-limit")));
            if (contextLength > 0 && PromptSize.nextPromptTokens(state.allMessages, List.of(), state.lastPromptTokens,
                    state.lastReplyTokens, state.messagesAtLastCall, charsPerToken) > contextLength) {
                return false;
            }
            var reply = invokeModelForLoop(modelForThisCall, state, contextLength, List.of());
            return !reply.hasToolExecutionRequests() && reply.text() != null && !reply.text().isBlank();
        } catch (RuntimeException e) {
            log.warn("agent {}: no report at the turn limit: {}", properties.agentName(), LogContent.reason(e));
            return false;
        }
    }

    /**
     * What an agent that ran out of turns did: the latest text it wrote (cut to {@link #MAX_UNFINISHED_TEXT_CHARS}), labelled unfinished,
     * then the descriptions of its tool calls (the same ones a finished finding carries). Empty
     * when it wrote nothing and made no call; nothing is summarized or invented.
     */
    private static String unfinishedWork(ToolLoopState state) {
        var work = new StringBuilder();
        // The closing report leads, so the cut below never takes it for what was written earlier.
        String beside = TurnContribution.beside(state.signalTexts);
        String last = state.lastModelText();
        String text = TurnContribution.leading(last, beside);
        if (!text.isEmpty()) {
            work.append(PromptFiles.section(BLOCKS_FILE, "unfinished")).append('\n')
                    .append(truncate(text, MAX_UNFINISHED_TEXT_CHARS));
        }
        if (state.ledger != null && state.ledger.holdsOutput()) {
            if (work.length() > 0) {
                work.append("\n\n");
            }
            work.append(state.ledger.manifest());
        }
        return work.toString();
    }

    /**
     * Mutable accumulator for one callWithToolLoop run: the growing message list,
     * token totals, per-tool/total failure counts, whether any tool ran, the raw
     * tool output, and the empty-turn retry counter. See callWithToolLoop's
     * inline rationale for why a tooler's raw output is its contribution and why
     * empty turns are retried.
     */
    private static final class ToolLoopState {
        /** Size of what a tooler holds to contribute: its stored calls, or the text gathered without a workspace. */
        long outputChars() {
            return ledger != null ? ledger.size() : toolOutput.length();
        }

        final List<ChatMessage> allMessages;
        private final int inputMessages;
        BooleanSupplier turnEnded = () -> false;
        long totalInput = 0;
        long totalOutput = 0;
        final Map<String, ToolFailureTracker> perToolFailures = new java.util.HashMap<>();
        int totalToolFailures = 0;
        // Identical calls seen in this evaluation, and whether one was refused.
        final ToolCallRepeatGuard repeatGuard = new ToolCallRepeatGuard();
        boolean repeatRefused = false;
        // Every tool call's outcome as "tool: error text", for the failed-gather rule.
        final List<String> failedCalls = new ArrayList<>();
        final List<String> failedTools = new ArrayList<>();
        // The same failures with their whole text, for whoever judges the cause.
        final List<String> toolErrors = new ArrayList<>();
        String lastFailedResult = null;
        boolean toolsExecuted = false;
        int toolCalls = 0;
        // Tools cut off for the rest of this turn after failing twice the same way, with their last error.
        final Map<String, String> cutOffTools = new java.util.LinkedHashMap<>();
        final StringBuilder toolOutput = new StringBuilder();
        // The files this loop's tool calls were stored as; null when the loop has no discussion thread.
        ToolCallLedger ledger;
        // The stored results the model saw only a view of.
        final List<UnreadResult> unread = new ArrayList<>();
        // What the replies that called the signal tool wrote beside the call, in order.
        final List<String> signalTexts = new ArrayList<>();
        int emptyNoToolsRetries = 0;
        // Whether the latest reply ended at the token limit instead of where the model meant to end.
        boolean replyCut = false;

        // The engine's reported prompt and reply sizes for the last turn, and the
        // message count right after its reply, so the next prompt's size can be
        // estimated from them plus the tool results added since.
        long lastPromptTokens = 0;
        long lastReplyTokens = 0;
        int messagesAtLastCall = 0;
        int modelCalls = 0;
        int rejectionRecoveries = 0;

        ToolLoopState(List<ChatMessage> messages) {
            this.allMessages = new ArrayList<>(messages);
            this.inputMessages = messages.size();
        }

        /**
         * The text of every assistant turn this loop produced (not the prompt, not
         * tool results), so a directive written beside a tool call is not lost.
         */
        String modelText() {
            StringBuilder sb = new StringBuilder();
            for (ChatMessage m : allMessages.subList(inputMessages, allMessages.size())) {
                if (m instanceof AiMessage ai && ai.text() != null && !ai.text().isEmpty()) {
                    sb.append(ai.text()).append('\n');
                }
            }
            return sb.toString();
        }

        /** Ends the loop when the discussion it works for has ended. */
        void stopIfEnded() {
            if (turnEnded.getAsBoolean()) {
                throw new TurnStoppedException();
            }
        }

        /** The text of the last assistant turn that wrote any, stripped; empty when none did. */
        String lastModelText() {
            for (int i = allMessages.size() - 1; i >= inputMessages; i--) {
                if (allMessages.get(i) instanceof AiMessage ai && ai.text() != null && !ai.text().isBlank()) {
                    return ai.text().strip();
                }
            }
            return "";
        }

        /** Note one tool result; an error result (see isGatherErrorResult) is kept with its text. */
        void recordGatherResult(String toolName, String result) {
            if (isGatherErrorResult(result)) {
                failedTools.add(toolName);
                failedCalls.add(toolName + ": " + truncate(result.strip(),
                        MAX_GATHER_ERROR_CHARS));
                toolErrors.add(toolName + ": " + result.strip());
                lastFailedResult = result;
            }
        }

        /** What the loop's tool calls came to so far. */
        ToolOutcome outcome() {
            return new ToolOutcome(toolCalls, toolErrors, unread);
        }

        /** True when at least one tool call returned data, so a finding can stand on it. */
        boolean hasSuccessfulCall() {
            return toolCalls > failedCalls.size();
        }

        /** True when tools ran and every result was an error: the gather produced no data. */
        boolean everyToolFailed() {
            return toolCalls > 0 && failedCalls.size() == toolCalls;
        }

        void recordTurn(dev.langchain4j.model.output.TokenUsage usage) {
            lastPromptTokens = usage == null || usage.inputTokenCount() == null ? 0 : usage.inputTokenCount();
            lastReplyTokens = usage == null || usage.outputTokenCount() == null ? 0 : usage.outputTokenCount();
            messagesAtLastCall = allMessages.size();
        }
    }

    /** Per-tool-result cap on a tooler's contribution. The tooler's model never reads the
     *  full result (it sees a stand-in when the result is large), and the spill writes the
     *  whole contribution to an object-store file leaving only a marker on the bus, so the
     *  cap only bounds a pathological response; a cluster-wide pod or resource list must
     *  arrive whole, because counts and rankings are computed over all of it. */
    static final int MAX_TOOL_RESULT_CHARS = 1_000_000;

    /** Truncate s to max chars, appending an ellipsis marker when cut. */
    static String truncate(String s, int max) {
        return TextCut.truncate(s, max);
    }

    /**
     * True when an agent's tool-free answer is an echo of its instructions rather than a
     * real answer: half or more of its lines are lines of the agent's own system prompt. Small models sometimes parrot their
     * prompt instead of answering, and publishing that corrupts the discussion. An answer
     * that quotes another document, such as the lines of a specification it reviews, is
     * not an echo even when those lines are written in ADL.
     */
    static boolean isInstructionEcho(String text, String ownPrompt) {
        if (text == null || text.isBlank()) return false;
        return mostlyCopiedFrom(text, ownPrompt);
    }

    /** Lines shorter than this are too generic to count as copied. */
    private static final int MIN_COPIED_LINE_CHARS = 12;

    /** True when at least half of the text's substantial lines appear verbatim in the source. */
    static boolean mostlyCopiedFrom(String text, String source) {
        if (source == null || source.isBlank()) return false;
        java.util.Set<String> sourceLines = normalizedLines(source).collect(java.util.stream.Collectors.toSet());
        List<String> lines = normalizedLines(text).filter(l -> l.length() >= MIN_COPIED_LINE_CHARS).toList();
        if (lines.isEmpty()) return false;
        long copied = lines.stream().filter(sourceLines::contains).count();
        return copied * 2 >= lines.size();
    }

    private static java.util.stream.Stream<String> normalizedLines(String s) {
        return s.lines().map(l -> l.strip().toLowerCase()).filter(l -> !l.isEmpty());
    }

    /**
     * Returns true when a tool result string represents a failure
     * (McpClientService wraps tool exceptions as {@code {"error": "..."}}).
     * Conservative: only matches the documented wrapper shape, not arbitrary
     * JSON that happens to contain the word "error" (e.g., a successful
     * tool returning a Prometheus error description).
     */
    private static boolean isToolErrorResult(String result) {
        if (result == null) return false;
        String trimmed = result.stripLeading();
        return trimmed.startsWith("{\"error\":") || trimmed.startsWith("{ \"error\":");
    }

    /** Longest error text kept per failed call in a failed-gather reason. */
    private static final int MAX_GATHER_ERROR_CHARS = 300;
    /** Longest failed-gather reason, all failed calls together. */
    private static final int MAX_GATHER_FAILED_REASON_CHARS = 1000;
    /** Room for the unfinished text an agent at its turn limit keeps; its call lines are kept whole. */
    private static final int MAX_UNFINISHED_TEXT_CHARS = 2000;
    /** A result longer than this is data, not a bare error message, whatever it starts with. */
    private static final int MAX_ERROR_TEXT_CHARS = 1000;
    /** Openings of a plain-text tool error (lower case); data is JSON or a table and starts otherwise. */
    private static final List<String> ERROR_TEXT_PREFIXES = List.of(
            "error:", "error calling ", "error executing ", "failed to ", "failed:", "unknown tool",
            "tool not found", "bad request", "forbidden", "unauthorized", "not found:", "unable to ",
            "gateway error", "gateway returned http");

    /**
     * True when a tool result is an error for the failed-gather rule: the structured
     * {@code {"error": ...}} wrapper, or a short plain-text message that opens with a
     * known error phrase (an MCP server may report a failure as bare text). Longer
     * results and JSON or table data are never errors. Used only to decide whether a
     * tooler gathered anything; the per-tool failure caps keep the stricter wrapper test.
     */
    static boolean isGatherErrorResult(String result) {
        if (result == null) return false;
        if (isToolErrorResult(result)) return true;
        String t = result.strip().toLowerCase(java.util.Locale.ROOT);
        return !t.isEmpty() && t.length() <= MAX_ERROR_TEXT_CHARS
                && ERROR_TEXT_PREFIXES.stream().anyMatch(t::startsWith);
    }

    /** Most characters of the last tool error that a failure message carries. */
    static final int FAILURE_ERROR_CHARS = 300;

    /**
     * The failure message's tail: the last error the tool returned, so a reader of the failure
     * (the coordinator, the dashboard) sees why the tool refused and does not read the repeat
     * count alone as a missing tool. The error is the decoded string of the {"error": "..."}
     * wrapper when the result has one, otherwise the result text, on one line and cut by
     * {@link TextCut}. The same text goes into the failure signal's lastError metadata
     * (DiscussionSubscriber), on purpose: the message is what the coordinator reads, the
     * metadata is what the dashboard reads.
     */
    static String lastErrorSuffix(ObjectMapper mapper, String result) {
        if (result == null || result.isBlank()) return "";
        String text = unwrapError(mapper, result.strip()).replaceAll("\\s+", " ").strip();
        return text.isEmpty() ? "" : ". Last error: " + TextCut.truncate(text, FAILURE_ERROR_CHARS);
    }

    private static String unwrapError(ObjectMapper mapper, String text) {
        try {
            var error = mapper.readTree(text).path("error");
            return error.isTextual() ? error.asText() : text;
        } catch (IOException | RuntimeException e) {
            return text;
        }
    }

    private static String truncateErrorForLog(String result) {
        return TextCut.truncate(result, 200);
    }

    /**
     * Result of pickMullingChatModel: the ChatModel to invoke, the name
     * of the server it routes to (empty string when falling back to
     * the static chatModel). Carries the serverName
     * up the call chain so DiscussionSubscriber can include it in the
     * agent's signal metadata for per-call attribution in the dashboard.
     * See [[Per-Call Server Attribution]] (Epic - JIT GPU Scheduling).
     * Tool-loop calls use {@code model}; simple (no-tool) calls stream from
     * {@code endpoint} with the agent's model settings instead.
     */
    private record MullingPick(ChatModel model, String serverName,
                                java.util.Optional<ai.kubemoot.agent.modelserver.Ticket> ticket,
                                String pickReason, String modelName, String endpoint,
                                long occupancyMiB, java.util.List<String> evicted, boolean coldLoad,
                                ai.kubemoot.agent.modelserver.PlacedCall call) {
        MullingPick(ChatModel model, String serverName,
                    java.util.Optional<ai.kubemoot.agent.modelserver.Ticket> ticket,
                    String pickReason, String modelName, String endpoint, long occupancyMiB) {
            this(model, serverName, ticket, pickReason, modelName, endpoint, occupancyMiB, java.util.List.of(),
                    false, null);
        }

        MullingPick withEvicted(java.util.List<String> models) {
            return new MullingPick(model, serverName, ticket, pickReason, modelName, endpoint, occupancyMiB, models,
                    coldLoad, call);
        }

        /** This pick, marked as placed where the model was not resident. */
        MullingPick withColdLoad(boolean cold) {
            return new MullingPick(model, serverName, ticket, pickReason, modelName, endpoint, occupancyMiB, evicted,
                    cold, call);
        }

        /** This pick, following {@code placed} from its placement decision to the call's measurements. */
        MullingPick withCall(ai.kubemoot.agent.modelserver.PlacedCall placed) {
            return new MullingPick(model, serverName, ticket, pickReason, modelName, endpoint, occupancyMiB, evicted,
                    coldLoad, placed);
        }
    }

    /**
     * Resolve a model's cold-load occupancy (MiB) for JIT placement.
     *
     * Resolution order:
     * <ol>
     *   <li>NATS KV {@code kubemoot_server_state}: the operator publishes
     *       per-model footprints from /api/ps (loaded) and /api/tags (on-disk).
     *       This is the normal, fast path.</li>
     *   <li>Parameter-count estimate (KvCacheEstimator): when no server state holds a
     *       footprint for the model, fall back to a rough bytes-per-parameter estimate
     *       so a ballpark fit check is possible.</li>
     * </ol>
     *
     * Shared by the mulling and triage paths so BOTH place via the same scheduler.
     * Returns 0 only when the model is genuinely unknown on every server AND the
     * name contains no parseable parameter count.
     */
    private long resolveOccupancyMiB(java.util.List<ServerState> states, String modelName) {
        return ai.kubemoot.agent.modelserver.EngineFits.occupancyMiB(states, modelName);
    }

    /**
     * Pick the ChatModel for THIS mulling call via JIT server selection and
     * claim a VRAM ticket on the chosen server. Falls back to the static
     * static {@link #chatModel} when the scheduler cannot be consulted
     * (selector/pool/ticket manager unwired, or the model footprint is unknown).
     *
     * <p>Model choice per call: the bound model when it is warm with a free slot;
     * otherwise a candidate model within the quality tolerance that is warm with a
     * free slot (no load, no eviction); otherwise the bound model's normal cost
     * ranking (queue at a warm copy, cold-load onto free room). See
     * {@link #placeCall}.</p>
     *
     * <p>When nothing has room: a model no GPU can ever hold stands aside with
     * reason model-too-large; a busy cluster waits for capacity through
     * {@code wait} and stands aside with reason accelerator-busy only when the thread ends
     * or the wait's safety limit passes.</p>
     *
     * <p>Ticket release is the caller's responsibility (try/finally around the
     * call). See {@code TicketManager} for the two-layer release guarantee.</p>
     */
    private MullingPick pickMullingChatModel(int promptCharCount, String kind) {
        return pickMullingChatModel(promptCharCount, ai.kubemoot.agent.modelserver.CapacityWait.NONE, null, kind);
    }

    private MullingPick pickMullingChatModel(int promptCharCount, ai.kubemoot.agent.modelserver.CapacityWait wait,
                                             String threadId, String kind) {
        var staticEndpoint = ModelBinding.staticEndpoint(properties);

        // Static-fallback guards (selector/pool unwired, ticket manager unwired,
        // or footprint unknown/unestimable). Resolution order for the footprint
        // is documented on resolveOccupancyMiB; zero means we cannot gate it.
        var states = (serverSelector != null) ? serverSelector.readState() : null;
        var staticModel = boundModel(states);
        if (states != null && !ai.kubemoot.agent.modelserver.AvailableModels.isDeclared(staticModel)) {
            // No model was bound to the agent and no ready server offers one: say so by name
            throw new ai.kubemoot.agent.modelserver.NoModelAvailableException(
                    "no ready model server offers a model (" + noStateReason() + ")");
        }
        long coldLoadFootprintMiB = (states != null) ? placementFootprintMiB(states, staticModel, staticModel) : 0L;
        var fallback = staticFallbackPick(staticModel, staticEndpoint, staticModel, coldLoadFootprintMiB);
        if (fallback.isPresent()) {
            return fallback.get();
        }
        // staticFallbackPick is always present when serverSelector is null, and
        // this explicit guard keeps the dereferences below locally provable.
        if (serverSelector == null) {
            return staticPick(STATIC_FALLBACK, staticModel, staticEndpoint);
        }
        MullingPick pick;
        try {
            var placed = heldOrPlaced(threadId, states, promptCharCount, kind);
            pick = placed.isPresent() ? placed.get()
                    : waitForCapacity(staticModel, coldLoadFootprintMiB, promptCharCount, wait, kind);
        } catch (PlacementUnavailableException e) {
            pick = placementUnavailablePick(e, staticModel, staticEndpoint, states);
        }
        callPlanner.callStarted(threadId, pick.modelName());
        return pick;
    }

    /**
     * The call's placement when the placement service cannot answer: the last server it chose for the
     * model when that server is still ready with the model, else the crew's declared endpoint. The call
     * holds no ticket, and its {@code pickReason} says it was placed without the service, so the
     * agent's signal reports the degraded placement and it is never silent.
     */
    private MullingPick placementUnavailablePick(PlacementUnavailableException e, String model,
                                                 String declaredEndpoint, java.util.List<ServerState> states) {
        String why = "placement service unavailable (degraded): " + e.getMessage();
        var lastKnown = chatModelPool == null ? java.util.Optional.<ServerState>empty()
                : callPlanner.lastKnownServer(model).flatMap(name -> states.stream()
                        .filter(st -> st.name().equals(name) && st.ready() && st.hasModelLoaded(model)).findFirst());
        if (lastKnown.isPresent()) {
            ServerState ps = lastKnown.get();
            log.warn("{}; placing {} on the last-known server {}", why, model, ps.name());
            ChatModel built = chatModelPool.forEndpoint(ps.chatEngine(), ps.endpointFor(model), model,
                    agentTemperature(), properties.model().maxTokens(),
                    java.time.Duration.ofMinutes(5), properties.model().think().orElse(null));
            return new MullingPick(built, ps.name(), java.util.Optional.empty(),
                    why + "; used the last-known server " + ps.name(), model, ps.endpointFor(model), 0L);
        }
        log.warn("{}; placing {} on the declared endpoint {}", why, model, declaredEndpoint);
        return staticPick(why + "; used the declared server", model, declaredEndpoint);
    }

    /**
     * The placement planned for this thread when the coordinator selected the
     * agent, when it still serves the call ({@link #heldStillServes}); otherwise its
     * claim is released and the call is placed against the state read now.
     */
    private java.util.Optional<MullingPick> heldOrPlaced(String threadId, java.util.List<ServerState> states,
                                                         int promptCharCount, String kind) {
        var held = callPlanner.takeHeld(threadId);
        if (held.isPresent() && heldStillServes(held.get(), states, promptTokens(promptCharCount))) {
            log.info("Using the placement planned at selection: {} on {}", held.get().model(),
                    held.get().pick().server().name());
            var planned = fromPlacement(held.get(), heldModelReason(states, held.get().model()));
            return java.util.Optional.of(planned.call() == null ? planned
                    : planned.withCall(planned.call().plannedAtSelection()));
        }
        held.ifPresent(h -> callPlanner.releaseTicket(h.pick().ticket()));
        var placed = placeCall(states, promptCharCount, kind);
        held.filter(CallPlanner.Placement::queued).ifPresent(h -> log.info(
                "Re-planned the queue planned at selection ({} on {}): {}", h.model(), h.pick().server().name(),
                placed.map(p -> p.modelName() + " on " + p.serverName()).orElse("no room now, waiting for capacity")));
        return placed;
    }

    /**
     * A held plan serves the call when its server is still ready, its context
     * holds the prompt (the plan was made before the prompt existed), and it owns
     * a call slot or a load it started. A plan that only queued on a busy copy is
     * placed again: the calls that held that copy's slots at selection may have
     * finished, or another model may have room now.
     */
    private static boolean heldStillServes(CallPlanner.Placement held, java.util.List<ServerState> states,
                                           long promptTokens) {
        String server = held.pick().server().name();
        return !held.queued() && states.stream().anyMatch(p -> p.name().equals(server) && p.ready()
                && ai.kubemoot.agent.modelserver.ContextFit.holds(p, held.model(), promptTokens));
    }

    /**
     * Nothing has room for the bound model now. Stand aside with reason
     * model-too-large when no known GPU can ever hold it; otherwise wait for a
     * capacity change and retry {@link #placeCall} on each one. The wait is
     * published to the shared demand view while it lasts.
     */
    private MullingPick waitForCapacity(String model, long footprintMiB, int promptCharCount,
                                        ai.kubemoot.agent.modelserver.CapacityWait wait, String kind) {
        requireFeasible(model, footprintMiB, promptTokens(promptCharCount));
        String busy = "model=" + model + " coldLoad=" + footprintMiB + "MiB: every accelerator that can hold it is busy";
        if (capacityWaiter == null || wait.threadEnded()) {
            throw ai.kubemoot.agent.modelserver.NoFitException.acceleratorBusy(model, busy);
        }
        callPlanner.waitStarted(model);
        var waitStart = Stopwatch.start();
        try {
            MullingPick placed = capacityWaiter.await(model, () -> {
                serverSelector.invalidateCache();
                return placeCall(serverSelector.readState(), promptCharCount, kind);
            }, wait);
            long waitedMs = waitStart.elapsedMs();
            if (placed.call() != null) {
                placed.call().waited(waitedMs);
            }
            if (performanceHistory != null) {
                performanceHistory.recordWait(placed.serverName(), placed.modelName(), waitedMs);
            }
            return placed;
        } catch (RuntimeException e) {
            if (performanceHistory != null) {
                performanceHistory.recordUnplacedWait(model, waitStart.elapsedMs());
            }
            throw e;
        } finally {
            callPlanner.waitEnded(model);
        }
    }

    /**
     * Refuses a call that no wait can place: a model no accelerator can ever hold or a prompt no
     * context window holds stands aside, and a model no ready server has downloaded fails the
     * call (an engine loads only what it has). See {@link PlacementFeasibility}.
     */
    private void requireFeasible(String model, long footprintMiB, long promptTokens) {
        var states = serverSelector.readState();
        java.util.function.ToLongFunction<String> footprint = m -> placementFootprintMiB(states, model, m);
        PlacementFeasibility.refusal(states, model, footprintMiB, mullingRanking(states).acceptable(),
                promptTokens, footprint, serverSelector::activeModelsOn).ifPresent(refusal -> {
                    log.info("Placement refused ({}): {}", refusal.code(), refusal.detail());
                    throw refusal.toException();
                });
    }

    /**
     * The estimated prompt size, in tokens, of a prompt of {@code promptCharCount}
     * characters, from this agent's learned characters per token. Unpadded: it
     * decides whether a prompt fits a context, where over-estimating refuses calls
     * that fit. The padded {@code KvCacheEstimator} estimate sizes VRAM instead.
     */
    private long promptTokens(int promptCharCount) {
        return charsPerToken.tokens(promptCharCount);
    }

    /** The (configured, bound) pair last logged, so a notice is logged once per change and not on every call. */
    private final java.util.concurrent.atomic.AtomicReference<String> lastBoundNotice =
            new java.util.concurrent.atomic.AtomicReference<>("");

    /**
     * A pick on the declared endpoint, with no server claimed: the last resort when the scheduler cannot be
     * consulted. Its model is the one named, built for that endpoint, never the injected default; with no
     * model bound and none offered there is nothing to call, and the call fails naming that cause.
     */
    private MullingPick staticPick(String reason, String model, String endpoint) {
        if (!ai.kubemoot.agent.modelserver.AvailableModels.isDeclared(model)) {
            throw new ai.kubemoot.agent.modelserver.NoModelAvailableException(
                    "no model is bound to the agent and no server offers one");
        }
        ChatModel named = chatModelPool == null ? chatModel : chatModelPool.forEndpoint(
                staticEngine(), endpoint, model, agentTemperature(),
                properties.model().maxTokens(), java.time.Duration.ofMinutes(5), properties.model().think().orElse(null));
        return new MullingPick(named, "", java.util.Optional.empty(), reason, model, endpoint, 0L);
    }

    /**
     * The model name the operator bound to this agent, or "unset" when it bound none. It is a preference
     * and a label for what a response reports, never the model a call uses: a call takes its model from
     * {@link #boundModel(java.util.List)}, over what the servers offer.
     */
    private String configuredModel() {
        return ModelBinding.modelName(properties.model().model());
    }

    private String boundModel(java.util.List<ServerState> states) {
        return boundModel(configuredModel(), states);
    }

    /**
     * The model this agent's calls are bound to, read against the servers' state now: the model the
     * operator bound to it when a ready server has it, otherwise the best model the servers offer.
     * The configured name is a preference and never what a call uses on its own: a model no server has
     * would fail the call, so the call goes to the best available one and the log says so. With no
     * state to read, or no model offered, it is the configured name, and the placement refuses the
     * call by naming the cause ({@link ai.kubemoot.agent.modelserver.NoModelAvailableException}).
     */
    private String boundModel(String configured, java.util.List<ServerState> states) {
        String bound = ai.kubemoot.agent.modelserver.AvailableModels.bound(configured, states);
        String pair = configured + " -> " + bound;
        if (bound != null && !bound.equals(configured) && !pair.equals(lastBoundNotice.getAndSet(pair))) {
            log.warn("The model {} is not on any ready server; calls use the best available model, {}",
                    configured, bound);
        }
        return bound;
    }

    /**
     * One placement attempt against the given server state; empty when no
     * server has room right now. {@link CallPlanner#place} decides; with no
     * server state (NATS degraded), the direct-probe path decides.
     */
    private java.util.Optional<MullingPick> placeCall(java.util.List<ServerState> states, int promptCharCount,
                                                      String kind) {
        String preferred = boundModel(states);
        if (states.isEmpty()) {
            // Readiness is unknown, not "no server is ready": when no direct probe finds a fitting
            // endpoint, the call runs on the server this agent is bound to.
            String endpoint = ModelBinding.staticEndpoint(properties);
            return degradedMullingPick(preferred, endpoint)
                    .or(() -> {
                        log.warn("Readiness unknown ({}): the call runs on the bound server {}", noStateReason(), endpoint);
                        return java.util.Optional.of(staticPick(STATIC_FALLBACK + " (readiness unknown)", preferred, endpoint));
                    });
        }
        var ranking = mullingRanking(states, true);
        return callPlanner.place(placementRequest(ranking, states, promptCharCount, kind))
                .map(p -> fromPlacement(p, ranking.reasonFor(p.model())));
    }

    CallPlanner.PlacementRequest placementRequest(java.util.List<ServerState> states, int promptCharCount,
                                                          String kind) {
        return placementRequest(mullingRanking(states, true), states, promptCharCount, kind);
    }

    CallPlanner.PlacementRequest placementRequest(
            ai.kubemoot.agent.modelserver.ModelCandidates.Ranking ranking, java.util.List<ServerState> states,
            int promptCharCount, String kind) {
        String bound = boundModel(states);
        // Phase D: each model's KV-cache need for this call, so the predictor's gate
        // factors in in-flight context-size pressure. Conservative (overestimate).
        return requestFor(ranking, states, m -> placementFootprintMiB(states, bound, m),
                promptCharCount, properties.model().maxTokens(), true, kind);
    }

    /**
     * The reason a plan made at selection chose its model, found again when the plan is
     * taken: the blend's reason for the model under the state now, or {@code explore} when
     * the model is one the ranking would not have chosen and the work may be explored.
     */
    private String heldModelReason(java.util.List<ServerState> states, String model) {
        var ranking = mullingRanking(states, false);
        return explorationPick(ranking, model, workOf(CallObservation.KIND_TOOL_TURN))
                ? ai.kubemoot.agent.modelserver.QualityBlend.EXPLORE : ranking.reasonFor(model);
    }

    /** True when {@code model} is outside what an exploration-free ranking accepts, for work that may be explored. */
    static boolean explorationPick(ai.kubemoot.agent.modelserver.ModelCandidates.Ranking ranking, String model,
                                   String work) {
        return !ranking.reasons().isEmpty() && !ranking.acceptable().contains(model)
                && ai.kubemoot.agent.modelserver.QualityBlend.EXPLORABLE.contains(work);
    }

    /** Logs, and records on the call, why the model was chosen among the candidates (see QualityBlend). */
    private void recordModelChoice(ai.kubemoot.agent.modelserver.PlacedCall call, String model, String reason) {
        if (reason != null && !reason.isEmpty()) {
            log.info("Model {} chosen: {}", model, reason);
            if (call != null) {
                call.modelReason(reason);
            }
        }
    }

    private MullingPick fromPlacement(CallPlanner.Placement p, String modelReason) {
        var call = ai.kubemoot.agent.modelserver.PlacedCall.of(p);
        recordModelChoice(call, p.model(), modelReason);
        MullingPick pick = buildScheduledMullingPick(p.pick(), p.model(), p.footprintMiB())
                .withCall(call);
        return p.evicted().isEmpty() ? pick : pick.withEvicted(p.evicted());
    }

    /**
     * The models this mulling call may use: the bound model and the operator's
     * in-tolerance candidates, re-ranked by the rule's preferFaster against the speeds
     * the servers report. Without a candidate policy, or without preferFaster, it is
     * the bound model and its in-tolerance alternatives.
     */
    private ai.kubemoot.agent.modelserver.ModelCandidates.Ranking mullingRanking(java.util.List<ServerState> states) {
        return mullingRanking(states, false);
    }

    /**
     * The mulling ranking for this agent's kind of work, scored by what fitness runs
     * measured about each available model build. {@code mayExplore} is true only for the
     * ranking a call is placed by, which is the one that may take the exploration draw; its
     * reasons travel with the ranking to the call it places, never in a field of this service.
     */
    private ai.kubemoot.agent.modelserver.ModelCandidates.Ranking mullingRanking(java.util.List<ServerState> states,
                                                                              boolean mayExplore) {
        return rankPhase(boundModel(states), states,
                candidatePolicy == null ? null : candidatePolicy::mullingRanking,
                qualityContext(states, CallObservation.KIND_TOOL_TURN, mayExplore));
    }

    /** What scoring a call of {@code kind} by measured quality needs; null without a candidate policy. */
    private CandidatePolicy.QualityContext qualityContext(java.util.List<ServerState> states, String kind,
                                                          boolean mayExplore) {
        return candidatePolicy == null ? null
                : new CandidatePolicy.QualityContext(workOf(kind), states, mayExplore);
    }

    /**
     * One phase's ranking of {@code bound} and its candidates against the speeds in
     * {@code states}; the bound model alone when the phase has no policy ({@code phase} null).
     */
    private ai.kubemoot.agent.modelserver.ModelCandidates.Ranking rankPhase(String bound,
            java.util.List<ServerState> states, CandidatePolicy.PhaseRanker phase,
            CandidatePolicy.QualityContext ctx) {
        if (phase == null) {
            return new ai.kubemoot.agent.modelserver.ModelCandidates.Ranking(bound, java.util.List.of());
        }
        // Only what a ready server has now: the candidates also list models of servers that are down.
        if (states.isEmpty()) {
            // Readiness is unknown (no server state could be read, as with no placement service): nothing
            // is known to be unready, so nothing is filtered and the call goes to the bound server.
            return new ai.kubemoot.agent.modelserver.ModelCandidates.Ranking(bound, java.util.List.of(),
                    java.util.Map.of(bound, "readiness unknown: no server state, the bound model is used"));
        }
        return phase.rank(bound, m -> measuredSpeed(states, m), ctx)
                .onlyAvailable(m -> states.stream().anyMatch(st -> st.ready() && st.hasModel(m)), bound);
    }

    /**
     * A placement request for a ranking: the preferred model and its alternatives, with
     * each model's KV-cache need for a prompt of {@code promptChars} and
     * {@code outputTokens} of output.
     */
    private CallPlanner.PlacementRequest requestFor(ai.kubemoot.agent.modelserver.ModelCandidates.Ranking ranking,
            java.util.List<ServerState> states, java.util.function.ToLongFunction<String> footprint,
            int promptChars, int outputTokens, boolean mayUnload, String kind) {
        return new CallPlanner.PlacementRequest(ranking.preferred(), ranking.alternatives(), states, footprint,
                m -> ai.kubemoot.agent.modelserver.KvCacheEstimator.kvNeedMiB(m, promptChars, outputTokens),
                promptTokens(promptChars), mayUnload, expectedOutput(kind));
    }

    /**
     * What this agent's calls of {@code kind} on a model have generated lately, by model
     * name, for the placement to plan the generation with; 0 for a model it has no
     * history of.
     */
    private java.util.function.ToLongFunction<String> expectedOutput(String kind) {
        return m -> performanceHistory == null ? 0L : performanceHistory.expectedOutputTokens(m, kind);
    }

    /**
     * The best generation speed, in tokens per second, any ready server that has the
     * model reports for it: what calibration measured, or what solo crew calls observed
     * once there are enough. Zero when no server has measured it, which preferFaster
     * treats as unknown, never as slow.
     */
    static long measuredSpeed(java.util.List<ServerState> states, String model) {
        return states.stream()
                .filter(ServerState::ready)
                .filter(p -> p.hasModel(model))
                .map(p -> p.speedOf(model))
                .flatMap(java.util.Optional::stream)
                .mapToLong(ai.kubemoot.agent.modelserver.ModelSpeed::generateSpeed)
                .max().orElse(0L);
    }

    /**
     * The footprint a placement request carries for {@code model}: the bound model's
     * resolved occupancy, else what servers report. A model only a server whose
     * engine reserved its memory at start hosts (vLLM) has no footprint to report and
     * needs none, so it carries the ticket marker instead of zero, which would leave
     * that server out of every placement.
     */
    private long placementFootprintMiB(java.util.List<ServerState> states, String preferred, String model) {
        return ai.kubemoot.agent.modelserver.EngineFits.resolvedFootprintMiB(states, model, preferred);
    }

    /** Prompt size assumed when planning a first call whose conversation is not known. */
    private static final int PLAN_PROMPT_CHARS = 16_000;

    /**
     * {@link #commitToThread(String, long, String)} when the conversation is not
     * known: the plan assumes a prompt of {@link #PLAN_PROMPT_CHARS}.
     */
    public void commitToThread(String threadId, long selectedAtMs) {
        commitToThread(threadId, selectedAtMs, null);
    }

    /**
     * The coordinator selected this agent for {@code threadId}: publish its intent
     * for its candidate models and plan its first mulling call now, claiming the
     * capacity and starting a needed load so it overlaps triage. The plan is sized
     * from what is known at selection (the system prompt, the tool specs and the
     * conversation), so it lands on a server whose context holds the first call
     * instead of starting a load the real prompt then abandons. Runs on the
     * caller's thread; the discussion subscriber calls it from a worker.
     */
    public void commitToThread(String threadId, long selectedAtMs, String conversation) {
        if (serverSelector == null || ticketManager == null || chatModelPool == null) {
            return;
        }
        java.util.List<String> candidates = mullingRanking(serverSelector.readState()).acceptable();
        int planChars = planPromptChars(conversation);
        callPlanner.commitPlan(threadId, selectedAtMs, candidates, () -> {
            var states = serverSelector.readState();
            return states.isEmpty() ? java.util.Optional.empty()
                    : java.util.Optional.of(placementRequest(states, planChars, CallObservation.KIND_TOOL_TURN));
        });
    }

    /**
     * Characters the first mulling prompt will hold, from what is known at
     * selection. A lower bound: messages that arrive on the thread after selection
     * are not counted, and the tool loop's results come later still.
     */
    private int planPromptChars(String conversation) {
        if (conversation == null) {
            return PLAN_PROMPT_CHARS;
        }
        String system = loadSystemPrompt();
        long chars = (system == null ? 0 : system.length()) + PromptSize.chars(List.of(), tools().specs())
                + (long) conversation.length();
        return (int) Math.min(chars, Integer.MAX_VALUE);
    }

    /** The agent stood aside or the thread ended: release the plan made at selection. */
    public void releasePlan(String threadId) {
        if (callPlanner != null) {
            callPlanner.release(threadId);
        }
    }

    /**
     * The static-endpoint fallbacks that precede JIT scheduling. Returns a present
     * MullingPick when the scheduler cannot be consulted: selector/pool unwired
     * (unit tests), ticket manager unwired, or the cold-load footprint is neither
     * observed on any server nor estimable from the model name. Empty means the
     * caller should proceed to pickAndClaim with the (positive) footprint.
     */
    private java.util.Optional<MullingPick> staticFallbackPick(String staticModel,
            String staticEndpoint, String modelName, long coldLoadFootprintMiB) {
        if (serverSelector == null || chatModelPool == null) {
            return java.util.Optional.of(staticPick(STATIC_FALLBACK, staticModel, staticEndpoint));
        }
        if (ticketManager == null) {
            log.debug("TicketManager unwired - fallback to static endpoint (tests/degraded)");
            return java.util.Optional.of(staticPick(STATIC_FALLBACK, staticModel, staticEndpoint));
        }
        if (coldLoadFootprintMiB <= 0) {
            // Footprint neither observed on any server NOR estimable from the
            // model name (no parseable parameter count). Only now is the static
            // endpoint the genuine last resort.
            log.warn("Cold-load footprint unknown and unestimable for model {} - {} (degraded).",
                    modelName, STATIC_FALLBACK);
            return java.util.Optional.of(staticPick(STATIC_FALLBACK + " (footprint unknown)", staticModel, staticEndpoint));
        }
        return java.util.Optional.empty();
    }

    /**
     * Why there is no server state: the NATS read failed (with its error), or the
     * bucket had no current entries.
     */
    private String noStateReason() {
        return serverSelector == null ? "no scheduler"
                : serverSelector.lastReadError().map(e -> "server state read failed: " + e)
                        .orElse("no server state published");
    }

    /**
     * Placement with no server state in NATS (degraded window). The prober asks the
     * static endpoint, through the OpenAI-compatible model list, whether it serves the
     * model; the pick is that endpoint, with no fit gate (the list carries no memory
     * figure and there is no server state to compare one with). Empty when the endpoint
     * does not list the model or does not answer: the caller then runs on the bound
     * server, readiness unknown. With no prober, the static endpoint is the last resort.
     */
    private java.util.Optional<MullingPick> degradedMullingPick(String modelName, String staticEndpoint) {
        if (staticProber == null) {
            log.debug("No NATS server state and no staticProber - last-resort static endpoint");
            return java.util.Optional.of(staticPick(STATIC_FALLBACK + " (nats degraded)", modelName, staticEndpoint));
        }
        var engine = staticEngine();
        var serving = staticProber.serves(engine.chatBaseUrl(staticEndpoint), modelName);
        if (serving != StaticEndpointProber.Serving.SERVES) {
            log.info("No server state ({}): the static endpoint {} does not list {} ({})",
                    noStateReason(), staticEndpoint, modelName, serving);
            return java.util.Optional.empty();
        }
        log.info("No server state ({}): the static endpoint {} lists {}", noStateReason(), staticEndpoint, modelName);
        return java.util.Optional.of(staticPick(STATIC_FALLBACK + " (nats degraded, endpoint lists the model)",
                modelName, staticEndpoint));
    }

    /** Build the MullingPick for a server the scheduler chose and a ticket it claimed. */
    private MullingPick buildScheduledMullingPick(
            ai.kubemoot.agent.modelserver.Pick p,
            String modelName, long coldLoadFootprintMiB) {
        var ps = p.server();
        ai.kubemoot.agent.modelserver.ModelReadiness.ensure(serverSelector, callPlanner, p, modelName);
        // INFO (placement visibility): which server the scheduler chose, the
        // model, and the cold-load footprint estimate that drove the fit gate.
        // This is the trace needed to verify the scheduler keeps oversized models
        // off too-small GPUs; promote from debug so a live run shows every pick.
        log.info("JIT pick: server={} endpoint={} model={} coldLoadFootprintEstimate={}MiB totalVram={}MiB",
                ps.name(), ps.endpointFor(modelName), modelName, coldLoadFootprintMiB, ps.totalVramMiB());
        ChatModel built = chatModelPool.forEndpoint(
                ps.chatEngine(),
                ps.endpointFor(modelName),
                modelName,
                agentTemperature(),
                properties.model().maxTokens(),
                // Generous: a tool loop chains several calls on one model, and
                // individual tool failures are bounded by ToolCallFailure
                // thresholds in callWithToolLoop.
                java.time.Duration.ofMinutes(5),
                // Per-agent thinking control; empty leaves the model default.
                properties.model().think().orElse(null)
        );
        return new MullingPick(built, ps.name(), java.util.Optional.of(p.ticket()),
                p.score() != null ? p.score().reasoning() : "", modelName, ps.endpointFor(modelName), coldLoadFootprintMiB)
                .withColdLoad(!ps.hasModelLoaded(modelName));
    }

    private ToolExecutor findExecutor(String toolName) {
        if (!offeredThisTurn(toolName)) {
            return null;
        }
        for (var entry : tools().executors().entrySet()) {
            if (entry.getKey().name().equals(toolName)) {
                return entry.getValue();
            }
        }
        return null;
    }

    /**
     * The text and token counts of a no-tool call, and the model and server it ran
     * on ({@code modelUse}, null when the call's placement is not known).
     */
    public record SimpleLlmResult(String text, long inputTokens, long outputTokens, ModelUse modelUse) {
        public SimpleLlmResult(String text, long inputTokens, long outputTokens) {
            this(text, inputTokens, outputTokens, null);
        }

        /** This result, ran on {@code use}. */
        public SimpleLlmResult ranOn(ModelUse use) {
            return new SimpleLlmResult(text, inputTokens, outputTokens, use);
        }
    }

    /**
     * Simple LLM call without tools — returns response text plus token counts.
     * Used by advisory generation, triage, and synthesis for token tracking.
     */
    public SimpleLlmResult simpleLlmCallWithTokens(String systemPrompt, String userPrompt) {
        return simpleLlmCallFor(systemPrompt, userPrompt, window -> new SimplePrompt(systemPrompt, userPrompt));
    }

    /**
     * A simple call whose prompt is built after the scheduler has picked the model. The pick is made
     * for {@code pickSystem} and {@code pickUser} (their size decides which servers can take the
     * call); then {@code promptFor} is given the picked model's window and returns the prompt to send,
     * sized to that window. A call placed on another model, or in another round, gets its own window.
     */
    public SimpleLlmResult simpleLlmCallFor(String pickSystem, String pickUser,
                                            java.util.function.Function<PromptWindow, SimplePrompt> promptFor) {
        return placedSimpleCall(pickSystem, pickUser, (pick, window) -> {
            var prompt = promptFor.apply(window);
            return invokeSimpleCall(pick, buildSimpleMessages(prompt.system(), prompt.user()),
                    prompt.maxOutputTokens());
        });
    }

    /**
     * {@link #simpleLlmCallWithTokens} with one built-in tool offered. The model decides whether to call
     * it. A call the tool takes ends the exchange with an empty text; a call it refuses is answered with
     * the refusal, and the model writes its reply with no tool offered. A model without tool calling is
     * sent no tool. This is one exchange on one placement, not a tool loop.
     */
    public SimpleLlmResult simpleLlmCallOffering(String systemPrompt, String userPrompt, OfferedTool tool) {
        return placedSimpleCall(systemPrompt, userPrompt,
                (pick, window) -> invokeOffering(pick, buildSimpleMessages(systemPrompt, userPrompt), tool));
    }

    /** Places a coordinator call, runs {@code send} on the pick and records the outcome. */
    private SimpleLlmResult placedSimpleCall(String pickSystem, String pickUser,
            java.util.function.BiFunction<MullingPick, PromptWindow, SimpleLlmResult> send) {
        // Place this call through the JIT scheduler, same as the tool-loop path -
        // the scheduler must be the ONLY thing that picks a GPU. This is a
        // no-tools call (coordinator advisory/synthesis), so it does not use
        // callWithToolLoop, but it still asks pickMullingChatModel for the
        // server and claims/releases a VRAM ticket so concurrent calls account
        // for each other. See [[JIT is the sole scheduler]].
        int promptChars = (pickSystem == null ? 0 : pickSystem.length())
                + (pickUser == null ? 0 : pickUser.length());
        MullingPick pick = pickForSimpleCall(promptChars);
        String serverName = pick.serverName();
        // Outbound wire trace (no-tools path: advisory/synthesis/triage). Pair with
        // OLLAMA_DEBUG on the server to confirm the wire model matches intent.
        log.info("OUTBOUND inference (simple): agent={} endpoint={} model={} server={} reason={}",
                properties.agentName(), pick.endpoint(), pick.modelName(),
                serverName.isEmpty() ? "static" : serverName, pick.pickReason());
        var callStart = Stopwatch.start();
        // Assume failure and flip to success only after the call returns normally.
        // This records a failed scheduler outcome for ANY throwable (including Error)
        // without catching Error (S1181) - the throwable propagates untouched.
        boolean callFailed = true;
        var usage = CallUsage.NONE;
        try {
            var result = send.apply(pick, windowOf(pick));
            callFailed = false;
            usage = reportedUsage(result.inputTokens(), result.outputTokens());
            return result;
        } finally {
            long callDurationMs = callStart.elapsedMs();
            recordSchedulerOutcome(pick, serverName, callDurationMs, callFailed, usage);
        }
    }

    /**
     * The context window, in tokens, of the servers that hold this agent's model, or empty when none
     * publishes one or there is no server selector. A server that does not hold the model (an
     * embedding server, say) does not count: the smallest window among the servers that can run it is
     * the one a call placed without a known server must fit.
     */
    public java.util.OptionalLong simpleCallContextTokens() {
        if (serverSelector == null) {
            return java.util.OptionalLong.empty();
        }
        var states = serverSelector.readState();
        String model = boundModel(states);
        return states.stream().filter(p -> p.hasModel(model))
                .mapToLong(p -> p.contextLengthFor(model)).filter(window -> window > 0).min();
    }

    /**
     * The window of the model the scheduler picked: the picked server's window for the model, or
     * (for a static pick that names no server) the window of the servers that hold the model. Empty
     * when none is known.
     */
    private PromptWindow windowOf(MullingPick pick) {
        long picked = contextLengthOf(pick);
        java.util.OptionalLong tokens = java.util.OptionalLong.empty();
        if (picked > 0) {
            tokens = java.util.OptionalLong.of(picked);
        } else if (pick.serverName().isEmpty()) {
            tokens = simpleCallContextTokens();
        }
        final java.util.OptionalLong windowTokens = tokens;
        return new PromptWindow() {
            @Override
            public java.util.OptionalLong tokens() {
                return windowTokens;
            }

            @Override
            public java.util.OptionalLong roomAfter(String system, String user) {
                return roomIn(windowTokens, system, user);
            }
        };
    }

    /**
     * The room, in tokens, a call has left in {@code window} for more text: the window, minus the
     * estimated size of {@code systemPrompt} and {@code userPrompt} (counted with the same estimator
     * as an agent's tool loop: this agent's learned characters per token and the density of digits
     * and symbols), minus the reply reserve. Zero when the prompts already fill it; empty when the
     * window is unknown.
     */
    java.util.OptionalLong roomIn(java.util.OptionalLong window, String systemPrompt, String userPrompt) {
        if (window.isEmpty()) {
            return window;
        }
        long prompt = PromptSize.fullEstimateTokens(buildSimpleMessages(systemPrompt, userPrompt), List.of(),
                charsPerToken);
        return java.util.OptionalLong.of(Math.max(0,
                window.getAsLong() - prompt - ToolResultBudget.replyReserve(window.getAsLong())));
    }

    /** Estimated tokens of {@code text} as a message body, counted as an agent's tool results are. */
    public long estimateTokens(String text) {
        return charsPerToken.tokens(TokenDensity.countedChars(text));
    }

    /** Build the system+user message list for a no-tool call (system optional). */
    private static List<ChatMessage> buildSimpleMessages(String systemPrompt, String userPrompt) {
        List<ChatMessage> messages = new ArrayList<>();
        if (systemPrompt != null && !systemPrompt.isEmpty()) {
            messages.add(new SystemMessage(systemPrompt));
        }
        messages.add(new UserMessage(userPrompt));
        return messages;
    }

    /**
     * JIT-pick a server for a no-tool coordinator call. When every GPU is busy or
     * none can hold the model, the coordinator MUST still complete its
     * synthesis/advisory, so it falls back to the static endpoint the operator
     * assigned: a last resort, never a routine bypass. A prompt larger than every
     * context is rethrown instead, because the static endpoint would cut it without
     * an error; every caller handles a failed call visibly.
     */
    private MullingPick pickForSimpleCall(int promptChars) {
        try {
            return pickMullingChatModel(promptChars, CallObservation.KIND_SIMPLE);
        } catch (ai.kubemoot.agent.modelserver.NoFitException nfe) {
            if (ai.kubemoot.agent.modelserver.NoFitException.REASON_PROMPT_TOO_LARGE.equals(nfe.reason())) {
                throw nfe;
            }
            log.info("simpleLlmCall: no server fit ({}) - falling back to static endpoint", nfe.predictorReason());
            return staticPick(STATIC_FALLBACK + " (no-fit)",
                    boundModel(serverSelector == null ? null : serverSelector.readState()),
                    ModelBinding.staticEndpoint(properties));
        }
    }

    /** Send a no-tool chat request as a timed stream, record it, and return text + token counts. */
    private SimpleLlmResult invokeSimpleCall(MullingPick pick, List<ChatMessage> messages, int maxOutputTokens) {
        var response = exchange(pick, messages, List.of(), maxOutputTokens);
        return simpleResult(pick, response.aiMessage().text(), response.tokenUsage(), null);
    }

    private SimpleLlmResult invokeOffering(MullingPick pick, List<ChatMessage> messages, OfferedTool tool) {
        if (unmetCapabilitiesOf(pick.modelName())
                .contains(ai.kubemoot.agent.modelserver.ToolLessChatModel.TOOL_CALLING)) {
            return invokeSimpleCall(pick, messages, 0);
        }
        dev.langchain4j.model.chat.response.ChatResponse first;
        try {
            first = exchange(pick, messages, List.of(tool.spec()), 0);
        } catch (dev.langchain4j.exception.InvalidRequestException e) {
            // The published capabilities name only what the crew's rule requires, so a server can still
            // refuse tools. The call must not be lost to the offer: it is made once more as a plain call.
            log.warn("The request with {} was refused; sending it without the tool: {}", tool.spec().name(),
                    LogContent.reason(e));
            return invokeSimpleCall(pick, messages, 0);
        }
        var reply = first.aiMessage();
        if (!reply.hasToolExecutionRequests()) {
            return simpleResult(pick, reply.text(), first.tokenUsage(), null);
        }
        var refusal = tool.take(reply.toolExecutionRequests());
        if (refusal.isEmpty()) {
            return simpleResult(pick, "", first.tokenUsage(), null);
        }
        var answered = new ArrayList<ChatMessage>(messages);
        answered.add(reply);
        reply.toolExecutionRequests().forEach(
                call -> answered.add(ToolExecutionResultMessage.from(call, refusal.get())));
        var second = exchange(pick, answered, List.of(), 0);
        return simpleResult(pick, second.aiMessage().text(), second.tokenUsage(), first.tokenUsage());
    }

    /** The reply's result; {@code earlier} are the tokens of a first request of the same call. */
    private static SimpleLlmResult simpleResult(MullingPick pick, String text,
            dev.langchain4j.model.output.TokenUsage usage, dev.langchain4j.model.output.TokenUsage earlier) {
        return new SimpleLlmResult(text, inputTokens(usage) + inputTokens(earlier),
                outputTokens(usage) + outputTokens(earlier),
                new ModelUse(pick.modelName(), pick.serverName(), pick.call()));
    }

    /** One timed request of a coordinator call, offering {@code tools} when there are any. */
    private dev.langchain4j.model.chat.response.ChatResponse exchange(MullingPick pick, List<ChatMessage> messages,
            List<ToolSpecification> tools, int maxOutputTokens) {
        int maxTokens = maxOutputTokens > 0 ? Math.min(maxOutputTokens, properties.model().maxTokens())
                : properties.model().maxTokens();
        var model = chatModelPool.streamingForEndpoint(engineFor(pick.serverName()), pick.endpoint(),
                pick.modelName(), agentTemperature(), maxTokens,
                SIMPLE_CALL_TIMEOUT, properties.model().think().orElse(null));
        var context = callContextTaggingWork(pick.serverName(), pick.modelName(),
                CallObservation.KIND_SIMPLE, pick.coldLoad(), pick.call());
        lastSimpleCall.set(LastSimpleCall.NONE);
        var timed = sendTimed(model, messages, tools, SIMPLE_CALL_TIMEOUT, context);
        lastSimpleCall.set(new LastSimpleCall(timed.firstTokenMs(), pick.coldLoad()));
        var usage = timed.response().tokenUsage();
        contextMeter.promptTokens(pick.modelName(), usage == null ? null : usage.inputTokenCount());
        return timed.response();
    }

    /**
     * Sends {@code messages} as one timed stream and records it in the performance
     * history when {@code context} is set, whether it succeeds or fails.
     */
    private StreamedChat.Timed sendTimed(StreamingChatModel model, List<ChatMessage> messages,
                                         List<ToolSpecification> tools, Duration timeout,
                                         ai.kubemoot.agent.modelserver.CallContext context) {
        var start = Stopwatch.start();
        StreamedChat.Timed timed = null;
        try {
            var request = dev.langchain4j.model.chat.request.ChatRequest.builder().messages(messages);
            if (!tools.isEmpty()) {
                request.toolSpecifications(tools);
            }
            timed = StreamedChat.send(model, request.build(), timeout);
            return timed;
        } finally {
            if (context != null) {
                performanceHistory.observe(timed == null
                        ? context.measured(false, start.startedAtMs(), start.elapsedMs(), 0L, 0L)
                        : context.streamed(true, start.startedAtMs(), timed, inputTokens(timed.response().tokenUsage()),
                                outputTokens(timed.response().tokenUsage())), context.call());
            }
        }
    }

    private static long inputTokens(dev.langchain4j.model.output.TokenUsage usage) {
        return usage == null || usage.inputTokenCount() == null ? 0L : usage.inputTokenCount();
    }

    private static long outputTokens(dev.langchain4j.model.output.TokenUsage usage) {
        return usage == null || usage.outputTokenCount() == null ? 0L : usage.outputTokenCount();
    }

    /**
     * How calls reach the server's model server, from its engine type in the server
     * state; the static endpoint's declared engine when no server was chosen or its
     * state is not readable.
     */
    private ai.kubemoot.agent.modelserver.ChatEngine engineFor(String serverName) {
        if (serverSelector == null || serverName == null || serverName.isEmpty()) {
            return staticEngine();
        }
        return serverSelector.readState().stream()
                .filter(p -> serverName.equals(p.name()))
                .findFirst()
                .map(ai.kubemoot.agent.modelserver.ServerState::chatEngine)
                .orElseGet(this::staticEngine);
    }

    /** The engine of the static endpoint: its declared type, else a plain OpenAI-compatible server. */
    private ai.kubemoot.agent.modelserver.ChatEngine staticEngine() {
        return ai.kubemoot.agent.modelserver.ChatEngines.forType(ModelBinding.engineType(properties));
    }

    /**
     * The pick's model, wrapped so each request it sends is recorded in the scheduler's
     * performance history; the bare model when nothing records or the pick is static.
     */
    private ChatModel observed(MullingPick pick, String kind) {
        var context = callContextTaggingWork(pick.serverName(), pick.modelName(), kind, pick.coldLoad(), pick.call());
        ChatModel base = withoutToolsWhenUnmet(pick);
        ChatModel recorded = context == null ? base
                : new ai.kubemoot.agent.modelserver.ObservedChatModel(base, performanceHistory, context);
        return new ai.kubemoot.agent.context.MeteredChatModel(recorded, contextMeter, pick.modelName());
    }

    /**
     * The pick's model, or a model that sends no tools when the pick lacks tool calling (no
     * available model had it): see {@link ai.kubemoot.agent.modelserver.ToolLessChatModel}.
     */
    private ChatModel withoutToolsWhenUnmet(MullingPick pick) {
        return withoutToolsWhenUnmet(pick.model(), unmetCapabilitiesOf(pick.modelName()));
    }

    /** {@code model}, or a model that sends no tools when {@code unmet} says it cannot call them. */
    static ChatModel withoutToolsWhenUnmet(ChatModel model, List<String> unmet) {
        return unmet.contains(ai.kubemoot.agent.modelserver.ToolLessChatModel.TOOL_CALLING)
                ? new ai.kubemoot.agent.modelserver.ToolLessChatModel(model) : model;
    }

    /**
     * The capabilities the crew's mulling rule requires that {@code model} lacks, as the operator
     * published them with the candidate models; empty when it lacks none. A mulling turn is the
     * agent's work: the tool loop and the finding it gives.
     */
    public List<String> unmetCapabilitiesOf(String model) {
        return candidatePolicy == null || model == null ? List.of() : candidatePolicy.mullingUnmetOf(model);
    }

    /** The kind of work a call of {@code kind} does for this agent: see {@link ai.kubemoot.agent.modelserver.AgentWork}. */
    private String workOf(String kind) {
        var discuss = properties.discuss();
        return ai.kubemoot.agent.modelserver.AgentWork.effective(properties.work().orElse(null), discuss.role(),
                discuss.coordinator(), CallObservation.KIND_TRIAGE.equals(kind));
    }

    /**
     * Where a call is placed, read once as it starts. It also stamps the placed call with
     * its kind of work, the one point where the call and its kind are bound; null when nothing records or no
     * server was chosen (the static fallback).
     */
    private ai.kubemoot.agent.modelserver.CallContext callContextTaggingWork(String server, String model, String kind,
                                                                boolean coldLoad,
                                                                ai.kubemoot.agent.modelserver.PlacedCall call) {
        if (call != null) {
            call.work(workOf(kind));
        }
        if (performanceHistory == null || server == null || server.isEmpty()) {
            return null;
        }
        int active = callPlanner.activeCountFor(server);
        return new ai.kubemoot.agent.modelserver.CallContext(server, model, kind, coldLoad, active, call);
    }

    /**
     * Shared post-call scheduler bookkeeping for the JIT-selected server:
     * record observed latency, success/failure for the circuit breaker, the
     * per-(server, model) outcome EMA, the residency overlay on success, and
     * finally release the held VRAM ticket. For the static-fallback path (empty serverName) only
     * the call's usage is reported. Extracted from directLlmCall and
     * simpleLlmCallWithTokens, which performed the identical sequence.
     */
    private void recordSchedulerOutcome(MullingPick pick, String serverName,
                                        long callDurationMs, boolean callFailed,
                                        CallUsage usage) {
        heartbeatService.recordCallOutcome(!callFailed);
        if (serverName != null && !serverName.isEmpty()) {
            // Observed latency, the circuit breaker (a wedged server is excluded from future picks
            // for a cooldown, faster than the operator's 30s probe) and the per-(server, model)
            // outcome history the ranking weighs.
            callPlanner.recordOutcome(serverName, pick.modelName(), callDurationMs, !callFailed, usage);
            // Residency overlay (anti-thrash): on success the model just ran on this server, so it
            // is resident now. Record it immediately so other agents see it without waiting for
            // the ~30s probe.
            if (!callFailed && pick.occupancyMiB() > 0) {
                callPlanner.recordResidency(serverName, pick.modelName(), pick.occupancyMiB());
            }
        } else {
            // A call that skipped placement (a static fallback, no server state) is still counted against
            // the Moot's budget afterwards: only the check before the call was skipped.
            callPlanner.recordUnplacedUsage(callDurationMs, !callFailed, usage);
        }
        // Drop the held ticket so the next call sees the freed budget. Fires on EVERY path because
        // the store's expiry is only the safety net; the release is the fast reclaim. See
        // docs/architecture/scheduler.md "two-layer release guarantee".
        pick.ticket().ifPresent(callPlanner::releaseTicket);
    }

    /**
     * The usage a finished call reports to the Moot's budget: the model server's own token counts, as
     * the call's token usage carried them (0 when it carried none). Never an estimate: the
     * characters-per-token estimator sizes prompts and stays out of this path.
     */
    static CallUsage reportedUsage(long inputTokens, long outputTokens) {
        return new CallUsage(inputTokens, outputTokens);
    }

    /** The most recent simple call's first-token wait; {@link LastSimpleCall#NONE} when there is none. */
    public LastSimpleCall lastSimpleCall() {
        return lastSimpleCall.get();
    }

    /**
     * Simple LLM call without tools — used by advisory generation and synthesis.
     * Delegates to simpleLlmCallWithTokens and discards token counts.
     */
    public String simpleLlmCall(String systemPrompt, String userPrompt) {
        return simpleLlmCallWithTokens(systemPrompt, userPrompt).text();
    }

    /**
     * Triage inference — lightweight "should I contribute?" check using the triage model.
     * No tools, no RAG, just a quick assessment. Returns the raw response text.
     * Uses direct HTTP to Ollama API to avoid LangChain4j/Quarkus named model issues in native builds.
     * The triage model is the smaller, faster model.
     */
    public String triageChat(String systemPrompt, String conversation) {
        return triageChatWithTokens(systemPrompt, conversation).text();
    }

    /**
     * Triage-model variant of {@link #simpleLlmCallWithTokens} — runs the call on
     * the fast triage model instead of the coordinator's
     * reasoning-tier model, and returns the token counts. Used for the coordinator's
     * CLASSIFICATION sub-tasks (advisory generation, subcommittee triage selection),
     * which are JSON-classification, not reasoning — keeping them off the larger model
     * cuts the per-call prefill cost. Synthesis stays on the reasoning model.
     * See the "Coordinator Model Tiering" card / agentic-consensus.md.
     */
    public SimpleLlmResult triageChatWithTokens(String systemPrompt, String conversation) {
        // WHERE the triage call runs is decided by the configured placement policy,
        // like every other call, with a claimed ticket; the call itself stays a
        // native-safe direct-HTTP Ollama call. It falls back to the static
        // triageEndpoint only when the scheduler cannot decide (NATS down, no fit).
        TriagePlacement placement = pickTriagePlacement(systemPrompt, conversation);
        String endpoint = placement.endpoint();
        var observedCall = callContextTaggingWork(placement.pickedServer(), placement.model(),
                CallObservation.KIND_TRIAGE, placement.coldLoad(), placement.call());

        Duration timeout = Duration.ofSeconds(properties.triageModel().timeoutSeconds());
        var model = chatModelPool.streamingForEndpoint(engineFor(placement.pickedServer()), endpoint, placement.model(),
                triageTemperature(), TRIAGE_MAX_TOKENS, timeout, null);
        var messages = new ArrayList<ChatMessage>();
        if (systemPrompt != null && !systemPrompt.isEmpty()) {
            messages.add(SystemMessage.from(systemPrompt));
        }
        messages.add(UserMessage.from(conversation));

        var start = Stopwatch.start();
        boolean ok = false;
        var reported = CallUsage.NONE;
        try {
            var timed = sendTimed(model, messages, List.of(), timeout, observedCall);
            var usage = timed.response().tokenUsage();
            ok = true;
            reported = reportedUsage(inputTokens(usage), outputTokens(usage));
            return new SimpleLlmResult(timed.response().aiMessage().text(), inputTokens(usage), outputTokens(usage))
                    .ranOn(new ModelUse(placement.model(), placement.pickedServer(), placement.call()));
        } catch (RuntimeException e) {
            throw new java.io.UncheckedIOException("Triage call failed: " + e.getMessage(), new IOException(e));
        } finally {
            recordTriageOutcome(placement, start.elapsedMs(), ok, reported);
        }
    }

    /**
     * JIT placement decision for a triage call: the endpoint to send to, the
     * chosen server name (empty when falling back to the static triageEndpoint),
     * the model occupancy used to claim VRAM, and the held ticket. Extracted from
     * triageChatWithTokens so the call body stays under the complexity gate.
     */
    private record TriagePlacement(String endpoint, String pickedServer, String model, long occupancy,
                                   java.util.Optional<ai.kubemoot.agent.modelserver.Ticket> ticket, boolean coldLoad,
                                   ai.kubemoot.agent.modelserver.PlacedCall call) {
        /** The static triage endpoint and the bound triage model, with no server claimed. */
        static TriagePlacement unscheduled(String endpoint, String model, long occupancy) {
            return new TriagePlacement(endpoint, "", model, occupancy, java.util.Optional.empty(), false, null);
        }
    }

    /**
     * Places the triage call through the configured placement policy, as mulling
     * calls are placed. Returns the static triageEndpoint (no server claimed) when
     * the scheduler is unwired, NATS is down, the footprint is unknown, or no
     * server fits.
     */
    private TriagePlacement pickTriagePlacement(String systemPrompt, String conversation) {
        String triageModelId = triageModelId();
        if (serverSelector == null || ticketManager == null) {
            return TriagePlacement.unscheduled(triageEndpoint(), triageModelId, 0L);
        }
        var states = serverSelector.readState();
        if (states.isEmpty()) {
            return TriagePlacement.unscheduled(triageEndpoint(), triageModelId, 0L);
        }
        String triageBound = boundModel(triageModelId, states);
        var ranking = triageRanking(triageBound, states);
        long occupancy = resolveOccupancyMiB(states, triageBound);
        if (occupancy <= 0 && ranking.alternatives().isEmpty()) {
            return TriagePlacement.unscheduled(triageEndpoint(), triageBound, 0L);
        }
        int promptChars = lengthOrZero(systemPrompt) + lengthOrZero(conversation);
        long promptTokens = promptTokens(promptChars);
        requireTriageContextFits(states, ranking.acceptable(), promptTokens);
        return claimTriagePlacement(states, ranking, triageBound, occupancy, promptChars);
    }

    /**
     * The models this triage call may use: the bound triage model and the operator's
     * in-tolerance triage candidates, re-ranked by the rule's preferFaster. Without a
     * candidate policy, or without a candidate list, it is the bound triage model alone.
     */
    private ai.kubemoot.agent.modelserver.ModelCandidates.Ranking triageRanking(String triageBound,
            java.util.List<ServerState> states) {
        return rankPhase(triageBound, states, candidatePolicy == null ? null : candidatePolicy::triageRanking,
                qualityContext(states, CallObservation.KIND_TRIAGE, false));
    }

    private static int lengthOrZero(String text) {
        return text == null ? 0 : text.length();
    }

    /** Throws NoFitException when no server's context window can hold the triage prompt. */
    private void requireTriageContextFits(List<ServerState> states, List<String> models, long promptTokens) {
        if (!ai.kubemoot.agent.modelserver.ContextFit.anyCanHold(states, models, promptTokens)) {
            throw ai.kubemoot.agent.modelserver.NoFitException.promptTooLarge(triageModelId(),
                    "triage prompt ~" + promptTokens + " tokens exceeds the largest context window ("
                            + ai.kubemoot.agent.modelserver.ContextFit.largestContext(states, models)
                            + " tokens) any server gives " + models);
        }
    }

    /**
     * Claim a server for the triage call through the configured placement policy,
     * as every other call is placed, or keep the static triageEndpoint when no
     * server fits. Triage is short and waits on nothing, so it never unloads idle
     * models to make room: it takes the preferred triage model warm with room, else an
     * in-tolerance candidate that is warm or fits now. A queued placement keeps its
     * ticket like any other; recordTriageOutcome releases it.
     */
    private TriagePlacement claimTriagePlacement(List<ServerState> states,
                                                 ai.kubemoot.agent.modelserver.ModelCandidates.Ranking ranking,
                                                 String triageBound, long occupancy, int promptChars) {
        try {
            var placed = callPlanner.place(requestFor(ranking, states,
                    m -> m.equals(triageBound) ? occupancy : placementFootprintMiB(states, triageBound, m),
                    promptChars, 2048, false, CallObservation.KIND_TRIAGE));
            if (placed.isPresent()) {
                return scheduledTriage(placed.get());
            }
            // pick empty (NoFit/degraded) -> keep the static triageEndpoint
        } catch (ai.kubemoot.agent.modelserver.NoFitException nfe) {
            log.info("triage: no server fit ({}) - static endpoint", nfe.predictorReason());
        } catch (PlacementUnavailableException e) {
            log.warn("triage: placement service unavailable ({}) - declared endpoint", LogContent.reason(e));
        }
        return TriagePlacement.unscheduled(triageEndpoint(), triageBound, occupancy);
    }

    /** The triage placement for a claimed pick: the model it chose, its endpoint, ticket and readiness. */
    private TriagePlacement scheduledTriage(CallPlanner.Placement p) {
        // Same readiness step as every other call: a model asleep on its server is
        // woken by the operator before the request is sent.
        ai.kubemoot.agent.modelserver.ModelReadiness.ensure(serverSelector, callPlanner, p.pick(), p.model());
        String endpoint = p.pick().server().endpointFor(p.model());
        String pickedServer = p.pick().server().name();
        log.info("OUTBOUND inference (triage): agent={} endpoint={} model={} server={}",
                properties.agentName(), endpoint, p.model(), pickedServer);
        return new TriagePlacement(endpoint, pickedServer, p.model(), p.footprintMiB(),
                java.util.Optional.of(p.pick().ticket()), p.coldLoad(),
                ai.kubemoot.agent.modelserver.PlacedCall.of(p));
    }

    /**
     * Post-triage-call scheduler bookkeeping for a JIT-selected server: record
     * latency, success/failure for the circuit breaker, residency on success, then
     * release the VRAM ticket. When the static fallback was used (empty server name) only its
     * usage is reported. Extracted from triageChatWithTokens's finally block.
     */
    private void recordTriageOutcome(TriagePlacement placement, long durMs, boolean ok,
                                     CallUsage usage) {
        if (!placement.pickedServer().isEmpty()) {
            // Triage feeds the server's latency and circuit breaker, not the per-model outcome history.
            callPlanner.recordOutcome(placement.pickedServer(), null, durMs, ok, usage);
            if (ok && placement.occupancy() > 0) {
                callPlanner.recordResidency(placement.pickedServer(), placement.model(), placement.occupancy());
            }
        } else {
            // the static triage endpoint skipped placement: its use is still counted against the budget
            callPlanner.recordUnplacedUsage(durMs, ok, usage);
        }
        placement.ticket().ifPresent(callPlanner::releaseTicket);
    }

    /** True when a triage model endpoint distinct from the primary model is configured. */
    public boolean hasDistinctTriageModel() {
        return ModelBinding.triageEndpoint(properties).isPresent();
    }

    /**
     * The turn context line with the caller after it, only when the crew exposes the caller to its
     * agents; otherwise the line without it.
     */
    public String turnContextLine(Requester requester, Principal principal) {
        Principal shown = properties.exposeCaller() ? principal : null;
        return TurnContext.line(requester, properties.namespace().orElse(null), properties.crew().orElse(null), shown);
    }

    private static void appendParagraph(StringBuilder sb, String text) {
        if (!text.isEmpty()) {
            sb.append(text).append("\n\n");
        }
    }

    String buildSystemMessage(String ragContext, String discussionThreadId, String query,
                                      Requester requester, Principal principal) {
        var sb = new StringBuilder();
        var systemPrompt = loadSystemPrompt();
        if (systemPrompt != null && !systemPrompt.isEmpty()) {
            sb.append(systemPrompt).append("\n\n");
        }
        // After the prompt and before anything that changes per question, so the prefix a prompt
        // cache holds is the same for the whole day.
        appendParagraph(sb, turnContextLine(requester, principal));
        if (ragContext != null && !ragContext.isEmpty()) {
            sb.append(ragContext).append("\n\n");
        }
        // Crew working memory: auto-inject what the crew has learned on this
        // cluster (e.g. discovered label/topology mappings) so the agent starts
        // already knowing it — RAG-style, every query. See [[Crew Working Memory]].
        if (crewMemory != null) {
            String mem = crewMemory.recallForContext(query, principal);
            if (mem != null && !mem.isEmpty()) {
                sb.append(mem).append("\n");
            }
        }
        // Discussion context. When chatting inside a discussion thread, expose the
        // threadId so prompt modules (e.g. scheduler-advisor) can reference it as
        // sourceThreadId for tools that need conversational continuity.
        if (discussionThreadId != null && !discussionThreadId.isEmpty()) {
            sb.append(PromptFiles.render(BLOCKS_FILE, "thread-id", Map.of("thread", discussionThreadId))).append("\n\n");
        }
        return sb.toString();
    }

    /** True when this agent's system prompt (its composed PromptModules) contains {@code text}. */
    public boolean systemPromptMentions(String text) {
        return loadSystemPrompt().contains(text);
    }

    /**
     * This agent's whole system prompt, with the turn context line after it: what an agent that
     * answers without tools is given, so its PromptModules govern the call.
     */
    public String agentSystemPrompt() {
        return TurnContext.appendTo(loadSystemPrompt(), turnContextLine(null, null));
    }

    private String loadSystemPrompt() {
        String prompt = renderSystemPrompt();
        contextMeter.promptRendered(prompt);
        return prompt;
    }

    private String renderSystemPrompt() {
        var promptFile = properties.systemPromptFile().orElse("");
        if (!promptFile.isEmpty()) {
            try {
                return renderToolList(Files.readString(Path.of(promptFile)));
            } catch (IOException e) {
                log.warn("Failed to read system prompt file {}: {}", promptFile, LogContent.reason(e));
            }
        }
        return renderToolList(properties.systemPrompt().orElse(""));
    }

    /** Names the tools this agent has registered now, so one the gateway added later is named too. */
    private String renderToolList(String prompt) {
        return ToolListPlaceholder.render(prompt, this::getToolNames);
    }

    /** Returns the model triage calls run on. */
    public String getTriageModelId() {
        return triageModelId();
    }

    /** Returns the triage model endpoint URL (for GPU label derivation). */
    public String getTriageEndpoint() {
        return triageEndpoint();
    }

    /**
     * The model triage calls run on: the dedicated triage model the operator bound, else the agent's
     * own. Read per call, so a binding the operator changes while the agent runs is followed.
     */
    private String triageModelId() {
        return ModelBinding.triageModelId(properties).orElseGet(this::configuredModel);
    }

    /** The static endpoint triage calls use when the scheduler cannot place them: the dedicated one, else the agent's. */
    private String triageEndpoint() {
        return ModelBinding.triageEndpoint(properties).orElseGet(() -> ModelBinding.staticEndpoint(properties));
    }

    /**
     * Pick up tools the gateway gained or lost since this agent last looked, so a tool
     * server registered after the agent started is used without restarting the pod.
     */
    void refreshTools() {
        if (mcpClient != null && mcpClient.refreshGatewayToolsIfStale()) {
            adoptGatewayTools();
        }
    }

    /** Takes the gateway's changed tool list as the agent's tools. */
    private void adoptGatewayTools() {
        // Read and set as one step: when another turn set the list meanwhile, this reads it again, so a
        // turn that read an earlier list cannot set it over a later one.
        var refreshed = toolSet.updateAndGet(previous -> ToolSet.of(mcpClient.getToolSpecifications()));
        contextMeter.toolsOffered(refreshed.specs());
        log.info("Tools refreshed for agent {}: {} MCP tools", properties.agentName(), refreshed.specs().size());
        // The person's tools follow the shared list. The caller is the one bound for the tool loop; before that
        // scope is bound (while the system prompt is built) the turn's tools were set by bindCallerTools.
        if (turnTools.get() != null) {
            CallerScope.current().ifPresent(caller -> setTurnTools(callerToolSet(caller)));
        }
    }

    /** Returns the list of available tool names (for triage prompt context). */
    public List<String> getToolNames() {
        refreshTools();
        return tools().specs().stream().map(dev.langchain4j.agent.tool.ToolSpecification::name).toList();
    }

    /** The names of the tools {@code caller} may use; the shared names for a caller with no verified person. */
    public List<String> getToolNames(Caller caller) {
        refreshTools();
        var personal = callerToolSet(caller);
        return (personal != null ? personal : tools()).specs().stream()
                .map(dev.langchain4j.agent.tool.ToolSpecification::name).toList();
    }

    public void clearConversation(String conversationId) {
        conversations.remove(conversationId);
    }

    // Request/Response records (framework-agnostic)
    /**
     * Where the facts of this turn were learned: the discussion thread, else the conversation. A
     * fact always names where it came from, so a conversation can take away what it taught.
     */
    static String learnedIn(ChatRequest request) {
        String thread = request.discussionThreadId();
        return thread == null || thread.isBlank() ? request.conversationId() : thread;
    }

    /**
     * A chat turn. retrievalQuery, when set, is what knowledge retrieval and crew memory
     * search with instead of the whole message: inside a discussion the message is the
     * formatted thread (brief, other agents' responses), while the user's question is
     * what the documents should match. requester, when set, is the person's time zone and
     * local date-time; every tool call of the turn carries it. caller, when set, is the conversation
     * and the principal that asked; every tool call of the turn carries their ids in {@code _meta}.
     */
    public record ChatRequest(String conversationId, String message, String crew, String discussionThreadId,
                              String retrievalQuery, Requester requester, Caller caller) {
        public ChatRequest(String conversationId, String message, String crew, String discussionThreadId,
                           String retrievalQuery, Requester requester) {
            this(conversationId, message, crew, discussionThreadId, retrievalQuery, requester, null);
        }
        public ChatRequest(String conversationId, String message, String crew, String discussionThreadId,
                           String retrievalQuery) {
            this(conversationId, message, crew, discussionThreadId, retrievalQuery, null, null);
        }
        public ChatRequest(String conversationId, String message, String crew, String discussionThreadId) {
            this(conversationId, message, crew, discussionThreadId, null, null, null);
        }
        public ChatRequest(String conversationId, String message, String crew) {
            this(conversationId, message, crew, null, null, null, null);
        }
        public ChatRequest(String conversationId, String message) {
            this(conversationId, message, null, null, null, null, null);
        }
        public ChatRequest {
            if (conversationId == null || conversationId.isEmpty()) {
                conversationId = java.util.UUID.randomUUID().toString();
            }
        }

        /** The text retrieval searches with: retrievalQuery when given, else the message. */
        public String retrievalText() {
            return retrievalQuery != null && !retrievalQuery.isBlank() ? retrievalQuery : message;
        }
    }

    /**
     * The outcome of a chat turn. {@code model} and {@code serverName} name where
     * the final inference call ran; {@code modelsUsed} lists the model and server of
     * each call behind the response, in call order. {@code tools} is what the turn's tool calls came
     * to; null when the runtime ran no tool loop for it.
     */
    public record ChatResult(String conversationId, String response, String model, String threadId,
                              long inputTokens, long outputTokens,
                              String serverName, String pickReason, List<String> evicted,
                              List<ModelUse> modelsUsed, String files, ToolOutcome tools, String beside) {
        public ChatResult {
            beside = beside == null ? "" : beside;
            evicted = evicted == null ? List.of() : evicted;
            modelsUsed = modelsUsed == null ? List.of() : List.copyOf(modelsUsed);
            files = files == null ? "" : files;
        }
        /** A result of a turn that wrote nothing beside a signal call. */
        @SuppressWarnings("java:S107") // the record's own fields
        public ChatResult(String conversationId, String response, String model, String threadId,
                          long inputTokens, long outputTokens,
                          String serverName, String pickReason, List<String> evicted,
                          List<ModelUse> modelsUsed, String files, ToolOutcome tools) {
            this(conversationId, response, model, threadId, inputTokens, outputTokens, serverName, pickReason,
                    evicted, modelsUsed, files, tools, "");
        }
        /** A result that says nothing about the turn's tool calls. */
        @SuppressWarnings("java:S107") // the record's own fields
        public ChatResult(String conversationId, String response, String model, String threadId,
                          long inputTokens, long outputTokens,
                          String serverName, String pickReason, List<String> evicted,
                          List<ModelUse> modelsUsed, String files) {
            this(conversationId, response, model, threadId, inputTokens, outputTokens, serverName, pickReason,
                    evicted, modelsUsed, files, null);
        }
        /** A result whose agent stored no files. */
        public ChatResult(String conversationId, String response, String model, String threadId,
                          long inputTokens, long outputTokens,
                          String serverName, String pickReason, List<String> evicted,
                          List<ModelUse> modelsUsed) {
            this(conversationId, response, model, threadId, inputTokens, outputTokens, serverName, pickReason,
                    evicted, modelsUsed, "");
        }
        /**
         * Where the final call ran: the last entry of {@code modelsUsed}, or the
         * result's {@code model} and {@code serverName} when no call is listed.
         */
        public ModelUse lastModelUse() {
            return modelsUsed.isEmpty() ? new ModelUse(model, serverName) : modelsUsed.get(modelsUsed.size() - 1);
        }
        /** One call: the model and server the result names. */
        public ChatResult(String conversationId, String response, String model, String threadId,
                          long inputTokens, long outputTokens,
                          String serverName, String pickReason, List<String> evicted) {
            this(conversationId, response, model, threadId, inputTokens, outputTokens, serverName, pickReason,
                    evicted, model == null || model.isEmpty() ? List.of() : List.of(new ModelUse(model, serverName)));
        }
        /** Without evictions: the call needed no model unloaded. */
        public ChatResult(String conversationId, String response, String model, String threadId,
                          long inputTokens, long outputTokens, String serverName, String pickReason) {
            this(conversationId, response, model, threadId, inputTokens, outputTokens, serverName, pickReason,
                    List.of());
        }
        /** Convenience constructor without token counts or server attribution. */
        public ChatResult(String conversationId, String response, String model, String threadId) {
            this(conversationId, response, model, threadId, 0, 0, "", "");
        }
        /** Convenience constructor without server attribution (legacy callers; pre-JIT). */
        public ChatResult(String conversationId, String response, String model, String threadId,
                          long inputTokens, long outputTokens) {
            this(conversationId, response, model, threadId, inputTokens, outputTokens, "", "");
        }
        /** Convenience constructor without pickReason (callers pre-FitPredictor v2). */
        public ChatResult(String conversationId, String response, String model, String threadId,
                          long inputTokens, long outputTokens, String serverName) {
            this(conversationId, response, model, threadId, inputTokens, outputTokens, serverName, "");
        }
    }

    private static class Conversation {
        private final List<ChatMessage> messages = new ArrayList<>();
        private static final int MAX_HISTORY = 20;

        Conversation(String id) {}

        synchronized void addMessage(ChatMessage message) {
            messages.add(message);
            while (messages.size() > MAX_HISTORY) messages.removeFirst();
        }

        synchronized List<ChatMessage> getMessages() {
            return new ArrayList<>(messages);
        }
    }
}
