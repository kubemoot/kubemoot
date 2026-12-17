package ai.kubemoot.agent.chat;

import ai.kubemoot.agent.mcp.McpClientService;
import ai.kubemoot.agent.nats.AgentHeartbeatService;
import ai.kubemoot.agent.nats.DiscussionOrchestrator;
import ai.kubemoot.agent.modelserver.CandidatePolicy;
import ai.kubemoot.agent.modelserver.CapacityWait;
import ai.kubemoot.agent.modelserver.ChatModelPool;
import ai.kubemoot.agent.modelserver.ModelSpeed;
import ai.kubemoot.agent.modelserver.Pick;
import ai.kubemoot.agent.modelserver.ServerSelector;
import ai.kubemoot.agent.modelserver.ServerState;
import ai.kubemoot.agent.modelserver.Ticket;
import ai.kubemoot.agent.modelserver.TicketManager;
import ai.kubemoot.agent.rag.RagClient;
import com.fasterxml.jackson.databind.ObjectMapper;
import dev.langchain4j.data.message.AiMessage;
import dev.langchain4j.model.chat.ChatModel;
import dev.langchain4j.model.chat.StreamingChatModel;
import dev.langchain4j.model.chat.request.ChatRequest;
import dev.langchain4j.model.chat.response.ChatResponse;
import dev.langchain4j.model.chat.response.StreamingChatResponseHandler;
import dev.langchain4j.model.output.TokenUsage;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;

import java.util.List;
import java.util.Map;
import java.util.Optional;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.ArgumentMatchers.anyDouble;
import static org.mockito.ArgumentMatchers.anyInt;
import static org.mockito.ArgumentMatchers.anyLong;
import static org.mockito.ArgumentMatchers.anyString;
import static org.mockito.ArgumentMatchers.eq;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.never;
import static org.mockito.Mockito.verify;
import static org.mockito.Mockito.when;

/**
 * The candidate list at work in the runtime: the mulling call and the triage call both
 * choose among the operator's candidates, favoring the model measured faster when the
 * rule asks for it ({@code preferFaster}), and triage never loads or evicts to do so.
 * The scheduler (ServerSelector) is mocked; ChatService's choice is real.
 */
class ChatServiceCandidateRankingTest {

    /** The bound model for both phases in ChatServiceToolLoopTest.stubProperties. */
    private static final String BOUND = "qwen2.5:32b";
    private static final String FAST = "qwen2.5:8b";
    private static final String EP = "http://ollama-a:11434";
    private static final ObjectMapper MAPPER = new ObjectMapper();

    private ServerSelector selector;
    private ChatModelPool pool;
    private TicketManager tickets;
    private ServerState rig;
    private Pick fastPick;

    @BeforeEach
    void setUp() {
        selector = mock(ServerSelector.class);
        pool = mock(ChatModelPool.class);
        tickets = mock(TicketManager.class);
        var driver = new ai.kubemoot.agent.modelserver.OllamaDriver(null);
        when(selector.driver()).thenReturn(driver);
        when(selector.driverFor(any())).thenReturn(driver);
        rig = rig(Map.of(BOUND, speed(20), FAST, speed(60)));
        fastPick = new Pick(rig, new Ticket("t-1", rig.name(), 512, "test", "2026-10-19T00:00:00Z"));
        when(selector.readState()).thenReturn(List.of(rig));
        when(selector.pickAndClaimWarm(anyString(), anyLong(), anyLong(), anyLong())).thenReturn(Optional.empty());
        when(selector.pickAndClaimWarm(eq(FAST), anyLong(), anyLong(), anyLong())).thenReturn(Optional.of(fastPick));
    }

    private static ModelSpeed speed(long generateTokensPerSecond) {
        return new ModelSpeed(1_000, 500, generateTokensPerSecond, 0, 0);
    }

    /** One server that has the fast model loaded and the bound model on disk. */
    private static ServerState rig(Map<String, ModelSpeed> speeds) {
        return new ServerState("ollama-a", EP, 1, 0, 0, List.of(FAST), true, "2026-10-19T00:00:00Z", 32_768,
                Map.of(FAST, 6_000L), Map.of(BOUND, 20_000L), 0L, Map.of(), speeds);
    }

    private static String candidates(long boundScore, long fastScore) {
        return "[{\"model\":\"" + BOUND + "\",\"score\":" + boundScore + "},"
                + "{\"model\":\"" + FAST + "\",\"score\":" + fastScore + "}]";
    }

    private ChatService service(String mulling, String triage, long preferFasterMulling, long preferFasterTriage) {
        var policy = new CandidatePolicy(MAPPER, Optional.ofNullable(mulling), Optional.ofNullable(triage),
                CandidatePolicy.DEFAULT_TOLERANCE, preferFasterMulling, preferFasterTriage);
        var mcp = mock(McpClientService.class);
        when(mcp.getToolSpecifications()).thenReturn(Map.of());
        return new ChatService(mock(ChatModel.class), mock(RagClient.class), mcp, mock(DiscussionOrchestrator.class),
                ChatServiceToolLoopTest.stubProperties(3, "tooler"),
                mock(AgentHeartbeatService.class), MAPPER, selector, pool, null, tickets, null,
                null, policy, null, null);
    }

    private void poolServes(String text) {
        var blocking = mock(ChatModel.class);
        var response = mock(ChatResponse.class);
        when(response.aiMessage()).thenReturn(new AiMessage(text));
        when(response.tokenUsage()).thenReturn(new TokenUsage(10, 5));
        when(blocking.chat(any(ChatRequest.class))).thenReturn(response);
        var streaming = mock(StreamingChatModel.class);
        var streamed = ChatResponse.builder().aiMessage(new AiMessage(text)).tokenUsage(new TokenUsage(10, 5)).build();
        org.mockito.Mockito.doAnswer(inv -> {
            StreamingChatResponseHandler handler = inv.getArgument(1);
            handler.onPartialResponse(text);
            handler.onCompleteResponse(streamed);
            return null;
        }).when(streaming).chat(any(ChatRequest.class), any(StreamingChatResponseHandler.class));
        when(pool.forEndpoint(any(), anyString(), anyString(), any(), anyInt(), any(), any())).thenReturn(blocking);
        when(pool.streamingForEndpoint(any(), anyString(), anyString(), any(), anyInt(), any(), any()))
                .thenReturn(streaming);
    }

    // ---- measured quality -----------------------------------------------------------

    @Test
    void triageUsesTheModelBuildMeasuredBestForTriageWhenAnAvailableServerHostsIt() {
        // Size says the bound model (70 over 65); the evidence for the warm model's build says it
        // triages perfectly and the bound model's build poorly.
        var boundBuild = "hf:org/bound@1";
        var fastBuild = "hf:org/fast@2";
        var withBuilds = new ServerState("ollama-a", EP, 1, 0, 0, List.of(FAST), true, "2026-10-19T00:00:00Z", 32_768,
                Map.of(FAST, 6_000L), Map.of(BOUND, 20_000L), 0L, Map.of(), Map.of(FAST, speed(60)), "ollama",
                Map.of(), null, null, null, Map.of(), Map.of(),
                Map.of(BOUND, new ai.kubemoot.agent.modelserver.ModelBuild(boundBuild, null, null, null, null, null),
                        FAST, new ai.kubemoot.agent.modelserver.ModelBuild(fastBuild, null, null, null, null, null)));
        when(selector.readState()).thenReturn(List.of(withBuilds));
        when(selector.pickAndClaimWarm(eq(FAST), anyLong(), anyLong(), anyLong()))
                .thenReturn(Optional.of(new Pick(withBuilds, fastPick.ticket())));
        var evidence = ai.kubemoot.agent.modelserver.ModelQualityEvidence.fixed(Map.of(
                ai.kubemoot.agent.modelserver.ModelQualityEvidence.key(boundBuild, "triage"),
                new ai.kubemoot.agent.modelserver.QualityBlend.Evidence(10, 2),
                ai.kubemoot.agent.modelserver.ModelQualityEvidence.key(fastBuild, "triage"),
                new ai.kubemoot.agent.modelserver.QualityBlend.Evidence(10, 10)));
        var policy = new CandidatePolicy(MAPPER, evidence,
                new CandidatePolicy.Rules(Optional.empty(), Optional.of(candidates(70, 65)), 10, 0, 0),
                new ai.kubemoot.agent.modelserver.QualityBlend.Settings(10, 0.0), () -> 1.0);
        var mcp = mock(McpClientService.class);
        when(mcp.getToolSpecifications()).thenReturn(Map.of());
        var chat = new ChatService(mock(ChatModel.class), mock(RagClient.class), mcp, mock(DiscussionOrchestrator.class),
                ChatServiceToolLoopTest.stubProperties(3, "tooler"),
                mock(AgentHeartbeatService.class), MAPPER, selector, pool, null, tickets, null,
                null, policy, null, null);
        poolServes("{}");

        var result = chat.triageChatWithTokens("system", "conversation");

        assertEquals(FAST, result.modelUse().model());
    }

    // ---- servers that are not ready ----------------------------------------------------

    /**
     * The candidates list a model only a server that is down holds. rankPhase limits every phase's
     * ranking to what a ready server has, so placement is never asked for the unready server's model.
     */
    @Test
    void triageNeverAsksPlacementForAModelOnlyAnUnreadyServerHas() {
        var down = new ServerState("vllm-rig0", "http://rig0:8000", 1, 0, 0, List.of(), false,
                "2026-10-19T00:00:00Z", 32_768, Map.of(), Map.of("down:70b", 40_000L), 0L, Map.of(), Map.of());
        when(selector.readState()).thenReturn(List.of(rig, down));
        poolServes("{}");

        // The bound model scores 70; the unready server's model 75, inside the tolerance, so an
        // unfiltered ranking lists it as an alternative.
        var result = service(null, "[{\"model\":\"" + BOUND + "\",\"score\":70},"
                + "{\"model\":\"down:70b\",\"score\":75}]", 0, 0).triageChatWithTokens("system", "conversation");

        verify(selector, never()).pickAndClaimWarm(eq("down:70b"), anyLong(), anyLong(), anyLong());
        verify(pool, never()).streamingForEndpoint(any(), anyString(), eq("down:70b"), any(), anyInt(), any(), any());
        assertTrue(List.of(BOUND, FAST).contains(result.modelUse().model()), result.modelUse().model());
    }

    // ---- triage ----------------------------------------------------------------

    @Test
    void triageWithPreferFasterRunsTheFasterWarmCandidate() {
        poolServes("{}");

        var result = service(null, candidates(70, 60), 0, 50).triageChatWithTokens("system", "conversation");

        verify(pool).streamingForEndpoint(any(), eq(EP), eq(FAST), any(), anyInt(), any(), any());
        verify(pool, never()).streamingForEndpoint(any(), anyString(), eq(BOUND), any(), anyInt(), any(), any());
        assertEquals(FAST, result.modelUse().model());
        verify(tickets).recordResidency(eq("ollama-a"), eq(FAST), anyLong());
        verify(tickets).release(fastPick.ticket());
    }

    @Test
    void triageWithoutPreferFasterKeepsTheBoundModelWhenItIsWarmElseUsesAWarmCandidate() {
        // The bound triage model is on disk only, the candidate within tolerance is warm: the
        // call joins the warm candidate instead of loading, as a mulling call does.
        poolServes("{}");

        service(null, candidates(70, 65), 0, 0).triageChatWithTokens("system", "conversation");

        verify(pool).streamingForEndpoint(any(), eq(EP), eq(FAST), any(), anyInt(), any(), any());
    }

    @Test
    void triageNeverUnloadsToMakeRoomForACandidate() {
        when(selector.pickAndClaimWarm(anyString(), anyLong(), anyLong(), anyLong())).thenReturn(Optional.empty());
        when(selector.pickAndClaimRoom(anyString(), anyLong(), anyLong(), anyLong())).thenReturn(Optional.empty());
        when(selector.pickAndClaimLoading(anyString(), anyLong(), anyLong(), anyLong())).thenReturn(Optional.empty());
        when(selector.pickAndClaim(anyString(), anyLong(), anyLong(), anyLong())).thenReturn(Optional.empty());
        poolServes("{}");

        service(null, candidates(70, 65), 0, 50).triageChatWithTokens("system", "conversation");

        verify(selector, never()).claimWithEvictions(anyString(), anyLong(), anyLong(), any(), any());
        verify(pool).streamingForEndpoint(any(), eq("http://localhost:11434"), eq(BOUND), any(), anyInt(), any(), any());
    }

    @Test
    void triageWithNoCandidateListRunsTheBoundModelAsBefore() {
        when(selector.pickAndClaimRoom(anyString(), anyLong(), anyLong(), anyLong())).thenReturn(Optional.of(fastPick));
        when(selector.pickAndClaim(anyString(), anyLong(), anyLong(), anyLong())).thenReturn(Optional.of(fastPick));
        poolServes("{}");

        var result = service(null, null, 0, 0).triageChatWithTokens("system", "conversation");

        assertEquals(BOUND, result.modelUse().model());
    }

    // ---- mulling ---------------------------------------------------------------

    @Test
    void aMullingCallWithPreferFasterRunsTheFasterWarmCandidate() {
        poolServes("answer");

        var result = service(candidates(70, 60), null, 50, 0)
                .directChat(new ChatService.ChatRequest("conv", "question"), true, CapacityWait.NONE);

        assertEquals(FAST, result.model());
    }

    @Test
    void aMullingCallWithoutPreferFasterKeepsTheBoundModelPreferred() {
        // Fast scores 20 points below the bound model: out of tolerance, so only the bound model qualifies.
        when(selector.pickAndClaimRoom(anyString(), anyLong(), anyLong(), anyLong())).thenReturn(Optional.of(fastPick));
        when(selector.pickAndClaim(anyString(), anyLong(), anyLong(), anyLong())).thenReturn(Optional.of(fastPick));
        poolServes("answer");

        service(candidates(70, 50), null, 0, 0)
                .directChat(new ChatService.ChatRequest("conv", "question"), true, CapacityWait.NONE);

        verify(selector, never()).pickAndClaimWarm(eq(FAST), anyLong(), anyLong(), anyLong());
    }

    // ---- measured speed --------------------------------------------------------

    @Test
    void measuredSpeedIsTheBestSpeedAReadyServerThatHasTheModelReports() {
        var slow = rig(Map.of(FAST, speed(30)));
        var observed = new ServerState("ollama-b", EP, 1, 0, 0, List.of(FAST), true, "t", 32_768,
                Map.of(FAST, 6_000L), Map.of(), 0L, Map.of(), Map.of(FAST, new ModelSpeed(1, 1, 40, 90, 12)));
        var notReady = new ServerState("ollama-c", EP, 1, 0, 0, List.of(FAST), false, "t", 32_768,
                Map.of(FAST, 6_000L), Map.of(), 0L, Map.of(), Map.of(FAST, speed(500)));
        var withoutTheModel = new ServerState("ollama-d", EP, 1, 0, 0, List.of(), true, "t", 32_768,
                Map.of(), Map.of(), 0L, Map.of(), Map.of(FAST, speed(900)));

        assertEquals(90, ChatService.measuredSpeed(List.of(slow, observed, notReady, withoutTheModel), FAST),
                "observed solo speed replaces the calibrated one; a server not ready or without the model is ignored");
        assertEquals(0, ChatService.measuredSpeed(List.of(slow), "never-measured"));
        assertEquals(0, ChatService.measuredSpeed(List.of(), FAST));
        assertTrue(ChatService.measuredSpeed(List.of(rig(Map.of())), FAST) == 0, "no speeds published is unmeasured");
    }

    // ---- a model lacking the capability the crew asked for ----------------------

    private static String candidatesLacking(String unmet) {
        return "[{\"model\":\"" + FAST + "\",\"score\":70,\"unmet\":[\"" + unmet + "\"]},"
                + "{\"model\":\"" + BOUND + "\",\"score\":60,\"unmet\":[\"" + unmet + "\"]}]";
    }

    /** A service with one tool, whose pool model records the requests it is sent. */
    private List<ChatRequest> toolsAvailableAndRecordedRequests(String mulling) {
        var sent = new java.util.ArrayList<ChatRequest>();
        var blocking = mock(ChatModel.class);
        when(blocking.chat(any(ChatRequest.class))).thenAnswer(inv -> {
            sent.add(inv.getArgument(0));
            var response = mock(ChatResponse.class);
            when(response.aiMessage()).thenReturn(new AiMessage("from general knowledge"));
            when(response.tokenUsage()).thenReturn(new TokenUsage(10, 5));
            return response;
        });
        when(pool.forEndpoint(any(), anyString(), anyString(), any(), anyInt(), any(), any())).thenReturn(blocking);
        var spec = dev.langchain4j.agent.tool.ToolSpecification.builder().name("lookup").description("d").build();
        var mcp = mock(McpClientService.class);
        when(mcp.getToolSpecifications()).thenReturn(Map.of(spec, mock(dev.langchain4j.service.tool.ToolExecutor.class)));
        var policy = new CandidatePolicy(MAPPER, Optional.of(mulling), Optional.empty(),
                CandidatePolicy.DEFAULT_TOLERANCE, 0L, 0L);
        var chat = new ChatService(mock(ChatModel.class), mock(RagClient.class), mcp, mock(DiscussionOrchestrator.class),
                ChatServiceToolLoopTest.stubProperties(3, "tooler"),
                mock(AgentHeartbeatService.class), MAPPER, selector, pool, null, tickets, null,
                null, policy, null, null);
        chat.directChat(new ChatService.ChatRequest("conv", "question"), true, CapacityWait.NONE);
        return sent;
    }

    @Test
    void aCallOnAModelLackingToolCallingSendsNoToolsAndCarriesTheFact() {
        var sent = toolsAvailableAndRecordedRequests(candidatesLacking("tool-calling"));
        assertTrue(!sent.isEmpty(), "the model was called");
        for (var request : sent) {
            assertTrue(request.toolSpecifications() == null || request.toolSpecifications().isEmpty(),
                    "no tool definitions go to a model that cannot call tools");
            assertTrue(request.messages().stream().anyMatch(m -> m instanceof dev.langchain4j.data.message.SystemMessage sm
                    && sm.text().equals(ai.kubemoot.agent.modelserver.ToolLessChatModel.fact())), "the turn carries the fact");
        }
    }

    @Test
    void aCallOnAModelLackingAnotherCapabilityStillOffersItsTools() {
        var sent = toolsAvailableAndRecordedRequests(candidatesLacking("reasoning"));
        assertTrue(!sent.isEmpty());
        assertTrue(sent.stream().anyMatch(r -> r.toolSpecifications() != null && !r.toolSpecifications().isEmpty()),
                "only a missing tool-calling takes the tools away");
        assertTrue(sent.stream().noneMatch(r -> r.messages().stream().anyMatch(m -> m instanceof
                dev.langchain4j.data.message.SystemMessage sm && sm.text().equals(ai.kubemoot.agent.modelserver.ToolLessChatModel.fact()))));
    }

    @Test
    void aMullingTurnReadsOnlyTheMullingRulesMissingCapabilities() {
        // The model meets the mulling rule but lacks tool-calling in the triage rule: its mulling tool turn keeps its tools.
        var triageOnly = "[{\"model\":\"" + FAST + "\",\"score\":70,\"unmet\":[\"tool-calling\"]}]";
        var chat = service(candidates(70, 60), triageOnly, 0, 0);
        assertTrue(chat.unmetCapabilitiesOf(FAST).isEmpty(), "triage's list does not decide the mulling turn");
        var inner = mock(ChatModel.class);
        assertTrue(ChatService.withoutToolsWhenUnmet(inner, chat.unmetCapabilitiesOf(FAST)) == inner);
    }

    @Test
    void aModelLackingToolCallingIsWrappedAndOtherModelsAreNot() {
        var inner = mock(ChatModel.class);
        assertTrue(ChatService.withoutToolsWhenUnmet(inner, List.of("tool-calling"))
                instanceof ai.kubemoot.agent.modelserver.ToolLessChatModel);
        assertTrue(ChatService.withoutToolsWhenUnmet(inner, List.of("tool-calling", "reasoning"))
                instanceof ai.kubemoot.agent.modelserver.ToolLessChatModel);
        assertTrue(ChatService.withoutToolsWhenUnmet(inner, List.of("reasoning")) == inner);
        assertTrue(ChatService.withoutToolsWhenUnmet(inner, List.of()) == inner);
    }

    @Test
    void theCapabilitiesAModelLacksComeFromThePublishedCandidates() {
        var chat = service(candidatesLacking("tool-calling"), null, 0, 0);
        assertEquals(List.of("tool-calling"), chat.unmetCapabilitiesOf(FAST));
        assertTrue(chat.unmetCapabilitiesOf("unlisted").isEmpty());
        assertTrue(chat.unmetCapabilitiesOf(null).isEmpty());
        assertTrue(service(candidates(70, 60), null, 0, 0).unmetCapabilitiesOf(FAST).isEmpty());
    }
}
