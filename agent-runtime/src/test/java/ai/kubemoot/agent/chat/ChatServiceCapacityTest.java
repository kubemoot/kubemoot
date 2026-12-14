package ai.kubemoot.agent.chat;

import ai.kubemoot.agent.mcp.McpClientService;
import ai.kubemoot.agent.nats.AgentHeartbeatService;
import ai.kubemoot.agent.nats.DiscussionOrchestrator;
import ai.kubemoot.agent.modelserver.CandidatePolicy;
import ai.kubemoot.agent.modelserver.CapacityWait;
import ai.kubemoot.agent.modelserver.ChatModelPool;
import ai.kubemoot.agent.modelserver.FakeCapacitySignal;
import ai.kubemoot.agent.modelserver.GpuCapacityWaiter;
import ai.kubemoot.agent.modelserver.NoFitException;
import ai.kubemoot.agent.modelserver.Pick;
import ai.kubemoot.agent.modelserver.ServerSelector;
import ai.kubemoot.agent.modelserver.ServerState;
import ai.kubemoot.agent.modelserver.RecordingCapacityWait;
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
import org.junit.jupiter.api.Tag;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.Timeout;

import java.util.List;
import java.util.Map;
import java.util.Optional;
import java.util.concurrent.TimeUnit;

import static org.junit.jupiter.api.Assertions.*;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.ArgumentMatchers.anyBoolean;
import static org.mockito.ArgumentMatchers.anyDouble;
import static org.mockito.ArgumentMatchers.anyInt;
import static org.mockito.ArgumentMatchers.anyLong;
import static org.mockito.ArgumentMatchers.anyString;
import static org.mockito.ArgumentMatchers.eq;
import static org.mockito.ArgumentMatchers.longThat;
import static org.mockito.Mockito.*;

/**
 * The mulling call's GPU choice: warm candidate models, waiting for capacity
 * when the cluster is busy, and the model-too-large refusal. The scheduler
 * (ServerSelector) is mocked; ChatService's placement logic is real.
 */
@Tag("medium")
class ChatServiceCapacityTest {

    /** The bound (preferred) model in ChatServiceToolLoopTest.stubProperties. */
    private static final String PREFERRED = "qwen2.5:32b";
    private static final String WARM_CANDIDATE = "qwen2.5:14b";
    private static final String EP = "http://ollama-a:11434";
    private static final ObjectMapper MAPPER = new ObjectMapper();

    private ChatModel staticModel;
    private McpClientService mcpClient;
    private ServerSelector selector;
    private ChatModelPool pool;
    private TicketManager tickets;
    private ai.kubemoot.agent.modelserver.PerformanceHistory history;

    @BeforeEach
    void setUp() {
        staticModel = mock(ChatModel.class);
        mcpClient = mock(McpClientService.class);
        when(mcpClient.getToolSpecifications()).thenReturn(Map.of());
        selector = mock(ServerSelector.class);
        pool = mock(ChatModelPool.class);
        tickets = mock(TicketManager.class);
        when(selector.driver()).thenReturn(new ai.kubemoot.agent.modelserver.OllamaDriver(null));
        when(selector.driverFor(any())).thenReturn(new ai.kubemoot.agent.modelserver.OllamaDriver(null));
    }

    /** A server with the given VRAM, the candidate model resident, the preferred model on disk. */
    private static ServerState server(long totalVramMiB) {
        return new ServerState("ollama-a", EP, 1, 0, 0, List.of(WARM_CANDIDATE), true,
                "2026-09-27T00:00:00Z", totalVramMiB, Map.of(WARM_CANDIDATE, 10_000L),
                Map.of(PREFERRED, 20_000L));
    }

    private static Pick pickOn(ServerState p) {
        return new Pick(p, new Ticket("t-1", p.name(), 512, "test", "2026-09-27T00:00:00Z"));
    }

    private static ChatModel answering(String text) {
        var model = mock(ChatModel.class);
        var response = mock(ChatResponse.class);
        when(response.aiMessage()).thenReturn(new AiMessage(text));
        when(response.tokenUsage()).thenReturn(new TokenUsage(10, 5));
        when(model.chat(any(ChatRequest.class))).thenReturn(response);
        return model;
    }

    /** A streaming model that answers {@code text} in one token and completes. */
    private static StreamingChatModel streamingAnswering(String text) {
        var model = mock(StreamingChatModel.class);
        var response = ChatResponse.builder().aiMessage(new AiMessage(text)).tokenUsage(new TokenUsage(10, 5)).build();
        doAnswer(inv -> {
            StreamingChatResponseHandler handler = inv.getArgument(1);
            handler.onPartialResponse(text);
            handler.onCompleteResponse(response);
            return null;
        }).when(model).chat(any(ChatRequest.class), any(StreamingChatResponseHandler.class));
        return model;
    }

    private void poolServes(String model, ChatModel chat) {
        when(pool.forEndpoint(any(), eq(EP), eq(model), any(), anyInt(), any(), any())).thenReturn(chat);
    }

    /** The model a call to the declared endpoint gets: a call builds its model for the endpoint it names, never the injected one. */
    private void poolServesAnyEndpoint(ChatModel chat) {
        when(pool.forEndpoint(any(), any(), anyString(), any(), anyInt(), any(), any())).thenReturn(chat);
    }

    private ChatService service(GpuCapacityWaiter waiter, String candidatesJson) {
        return service(waiter, candidatesJson, null);
    }

    /** A service whose calls are placed by {@code planner}; null uses the algorithm over {@code selector}. */
    private ChatService service(GpuCapacityWaiter waiter, String candidatesJson,
                                ai.kubemoot.agent.modelserver.CallPlacement planner) {
        var policy = new CandidatePolicy(MAPPER, Optional.ofNullable(candidatesJson), Optional.empty(),
                CandidatePolicy.DEFAULT_TOLERANCE, 0L, 0L);
        return new ChatService(staticModel, mock(RagClient.class), mcpClient, mock(DiscussionOrchestrator.class),
                ChatServiceToolLoopTest.stubProperties(3, "tooler"),
                mock(AgentHeartbeatService.class), MAPPER, selector, pool, null, tickets, null,
                waiter, policy, planner, history);
    }

    private static List<String> labels(List<ModelUse> uses) {
        return uses.stream().map(ModelUse::label).toList();
    }

    private static ChatService.ChatRequest request() {
        return new ChatService.ChatRequest("conv-gpu", "What is using the GPU?");
    }

    private static String candidates(long preferredScore, long candidateScore) {
        return "[{\"model\":\"" + PREFERRED + "\",\"score\":" + preferredScore + "},"
                + "{\"model\":\"" + WARM_CANDIDATE + "\",\"score\":" + candidateScore + "}]";
    }

    /** A server whose state names another engine is called through that engine's adapter. */
    @Test
    void aServerOnAnotherEngine_isCalledThroughItsAdapter() {
        var vllm = new ServerState("ollama-a", EP, 1, 0, 0, List.of(WARM_CANDIDATE), true,
                "2026-10-17T00:00:00Z", 32_768, Map.of(WARM_CANDIDATE, 10_000L), Map.of(PREFERRED, 20_000L),
                0L, Map.of(), Map.of(), "vllm");
        when(selector.readState()).thenReturn(List.of(vllm));
        when(selector.pickAndClaimWarm(eq(PREFERRED), anyLong(), anyLong(), anyLong())).thenReturn(Optional.empty());
        when(selector.pickAndClaimWarm(eq(WARM_CANDIDATE), anyLong(), anyLong(), anyLong()))
                .thenReturn(Optional.of(pickOn(vllm)));
        var vllmChat = answering("from vllm");
        when(pool.forEndpoint(eq(ai.kubemoot.agent.modelserver.ChatEngines.OPENAI_COMPATIBLE), eq(EP), eq(WARM_CANDIDATE),
                any(), anyInt(), any(), any())).thenReturn(vllmChat);

        var result = service(null, candidates(70, 60)).directChat(request(), true, CapacityWait.NONE);

        assertEquals("from vllm", result.response());
    }

    @Test
    void warmCandidateWithinTolerance_beatsColdLoadingThePreferredModel() {
        var rig = server(32_768);
        when(selector.readState()).thenReturn(List.of(rig));
        when(selector.pickAndClaimWarm(eq(PREFERRED), anyLong(), anyLong(), anyLong())).thenReturn(Optional.empty());
        when(selector.pickAndClaimWarm(eq(WARM_CANDIDATE), anyLong(), anyLong(), anyLong())).thenReturn(Optional.of(pickOn(rig)));
        var warmChat = answering("warm answer");
        poolServes(WARM_CANDIDATE, warmChat);

        var result = service(null, candidates(70, 60)).directChat(request(), true, CapacityWait.NONE);

        assertEquals("warm answer", result.response());
        assertEquals(WARM_CANDIDATE, result.model(), "the result reports the model the call ran on");
        assertEquals(List.of(WARM_CANDIDATE + "@ollama-a"), labels(result.modelsUsed()));
        assertEquals("algorithm", result.modelsUsed().get(0).call().policy(),
                "the call carries the placement that put it on the server");
        assertEquals("ollama-a", result.serverName());
        verify(pool).forEndpoint(eq(ai.kubemoot.agent.modelserver.ChatEngines.OLLAMA), eq(EP), eq(WARM_CANDIDATE),
                any(), anyInt(), any(), any());
        verify(selector, never()).pickAndClaim(anyString(), anyLong(), anyLong(), anyLong());
        verify(tickets).recordResidency("ollama-a", WARM_CANDIDATE, 10_000L);
        verifyNoInteractions(staticModel);
    }

    @Test
    void aScheduledCall_recordsEachRequestOnTheServerItRanOn() {
        history = mock(ai.kubemoot.agent.modelserver.PerformanceHistory.class);
        var rig = server(32_768);
        when(selector.readState()).thenReturn(List.of(rig));
        when(selector.pickAndClaimWarm(eq(PREFERRED), anyLong(), anyLong(), anyLong())).thenReturn(Optional.empty());
        when(selector.pickAndClaimWarm(eq(WARM_CANDIDATE), anyLong(), anyLong(), anyLong())).thenReturn(Optional.of(pickOn(rig)));
        when(tickets.activeCountFor("ollama-a")).thenReturn(2);
        poolServes(WARM_CANDIDATE, answering("warm answer"));

        service(null, candidates(70, 60)).directChat(request(), true, CapacityWait.NONE);

        var seen = org.mockito.ArgumentCaptor.forClass(ai.kubemoot.agent.modelserver.CallObservation.class);
        verify(history).observe(seen.capture(), any());
        var o = seen.getValue();
        assertEquals("ollama-a", o.server());
        assertEquals(WARM_CANDIDATE, o.model());
        assertEquals(ai.kubemoot.agent.modelserver.CallObservation.KIND_TOOL_TURN, o.kind());
        assertTrue(o.ok());
        assertFalse(o.coldStart(), "the candidate was resident when the call was placed");
        assertEquals(10, o.promptTokens());
        assertEquals(2, o.activeCalls());
    }

    @Test
    void aScheduledCall_isFollowedFromItsPlacementToWhatItMeasured() {
        var props = mock(ai.kubemoot.agent.config.AgentProperties.class);
        when(props.agentName()).thenReturn("a");
        when(props.namespace()).thenReturn(Optional.of("crew-ns"));
        var bucket = new ai.kubemoot.agent.modelserver.InMemoryKv();
        history = ai.kubemoot.agent.modelserver.PerformanceHistoryFixtures.direct(
                bucket.server(ai.kubemoot.agent.modelserver.PerformanceHistory.BUCKET), MAPPER, props);
        var rig = server(32_768);
        when(selector.readState()).thenReturn(List.of(rig));
        when(selector.pickAndClaimWarm(eq(PREFERRED), anyLong(), anyLong(), anyLong())).thenReturn(Optional.empty());
        when(selector.pickAndClaimWarm(eq(WARM_CANDIDATE), anyLong(), anyLong(), anyLong())).thenReturn(Optional.of(pickOn(rig)));
        poolServes(WARM_CANDIDATE, answering("warm answer"));

        var result = service(null, candidates(70, 60)).directChat(request(), true, CapacityWait.NONE);

        var call = result.modelsUsed().get(0).call().snapshot(true);
        assertEquals("algorithm", call.get("policy"));
        assertEquals("tool-turn", call.get("kind"));
        assertEquals("gather", call.get("work"), "a tooler with no declared word gathers");
        assertEquals(WARM_CANDIDATE, call.get("model"));
        assertEquals("ollama-a", call.get("server"));
        @SuppressWarnings("unchecked")
        var actual = (java.util.Map<String, Object>) call.get("actual");
        assertEquals(true, actual.get("ok"));
        assertEquals(10L, actual.get("inputTokens"));
        assertEquals(1, actual.get("requests"));
        assertFalse(call.containsKey("predicted"), "no server speeds are known here, so nothing was predicted");
    }

    @Test
    void aCallPlacedWhereTheModelIsNotResident_isRecordedCold() {
        history = mock(ai.kubemoot.agent.modelserver.PerformanceHistory.class);
        var rig = server(32_768);
        when(selector.readState()).thenReturn(List.of(rig));
        when(selector.pickAndClaimWarm(anyString(), anyLong(), anyLong(), anyLong())).thenReturn(Optional.empty());
        when(selector.pickAndClaim(eq(PREFERRED), anyLong(), anyLong(), anyLong())).thenReturn(Optional.of(pickOn(rig)));
        poolServes(PREFERRED, answering("cold answer"));

        service(null, null).directChat(request(), true, CapacityWait.NONE);

        var seen = org.mockito.ArgumentCaptor.forClass(ai.kubemoot.agent.modelserver.CallObservation.class);
        verify(history).observe(seen.capture(), any());
        assertEquals(PREFERRED, seen.getValue().model());
        assertTrue(seen.getValue().coldStart());
    }

    @Test
    void warmCandidateOutOfTolerance_keepsThePreferredModel() {
        var rig = server(32_768);
        when(selector.readState()).thenReturn(List.of(rig));
        when(selector.pickAndClaimWarm(anyString(), anyLong(), anyLong(), anyLong())).thenReturn(Optional.empty());
        when(selector.pickAndClaim(eq(PREFERRED), anyLong(), anyLong(), anyLong())).thenReturn(Optional.of(pickOn(rig)));
        poolServes(PREFERRED, answering("quality answer"));

        var result = service(null, candidates(70, 30)).directChat(request(), true, CapacityWait.NONE);

        assertEquals("quality answer", result.response());
        assertEquals(PREFERRED, result.model());
        verify(selector, never()).pickAndClaimWarm(eq(WARM_CANDIDATE), anyLong(), anyLong(), anyLong());
        verify(pool).forEndpoint(any(), eq(EP), eq(PREFERRED), any(), anyInt(), any(), any());
    }

    @Test
    void preferredModelWarmWithRoom_isUsedEvenWhenACandidateIsAlsoWarm() {
        var rig = server(32_768);
        when(selector.readState()).thenReturn(List.of(rig));
        when(selector.pickAndClaimWarm(eq(PREFERRED), anyLong(), anyLong(), anyLong())).thenReturn(Optional.of(pickOn(rig)));
        poolServes(PREFERRED, answering("preferred answer"));

        var result = service(null, candidates(70, 70)).directChat(request(), true, CapacityWait.NONE);

        assertEquals(PREFERRED, result.model());
        verify(selector, never()).pickAndClaimWarm(eq(WARM_CANDIDATE), anyLong(), anyLong(), anyLong());
    }

    @Test
    void modelNoGpuCanHold_standsAsideAsModelTooLarge_withoutWaiting() {
        when(selector.readState()).thenReturn(List.of(server(16_384)));
        when(selector.pickAndClaimWarm(anyString(), anyLong(), anyLong(), anyLong())).thenReturn(Optional.empty());
        when(selector.pickAndClaim(anyString(), anyLong(), anyLong(), anyLong())).thenReturn(Optional.empty());
        var signal = new FakeCapacitySignal();
        var wait = new RecordingCapacityWait();

        var nfe = assertThrows(NoFitException.class, () -> service(new GpuCapacityWaiter(signal, 60, 90), null)
                .directChat(request(), true, wait));

        assertEquals(NoFitException.REASON_MODEL_TOO_LARGE, nfe.reason());
        assertEquals(PREFERRED, nfe.model());
        assertTrue(wait.waiting.isEmpty(), "a model that never fits does not wait");
        assertEquals(0, signal.awaits.get());
    }

    @Test
    @Timeout(value = 10, unit = TimeUnit.SECONDS)
    void saturatedCluster_waitsThenRunsWhenCapacityArrives() {
        history = mock(ai.kubemoot.agent.modelserver.PerformanceHistory.class);
        var rig = server(32_768);
        when(selector.readState()).thenReturn(List.of(rig));
        when(selector.pickAndClaimWarm(anyString(), anyLong(), anyLong(), anyLong())).thenReturn(Optional.empty());
        when(selector.pickAndClaim(eq(PREFERRED), anyLong(), anyLong(), anyLong()))
                .thenReturn(Optional.empty(), Optional.empty(), Optional.of(pickOn(rig)));
        poolServes(PREFERRED, answering("after the wait"));
        var signal = new FakeCapacitySignal();
        // Another agent's ticket release arrives as a KV change once this one waits.
        var wait = new RecordingCapacityWait().whenWaiting(signal::nudge);

        var result = service(new GpuCapacityWaiter(signal, 60, 90), null).directChat(request(), true, wait);

        assertEquals("after the wait", result.response());
        verify(history).recordWait(eq("ollama-a"), eq(PREFERRED), longThat(ms -> ms >= 0));
        assertEquals(List.of(PREFERRED), wait.waiting);
        assertEquals(List.of(PREFERRED), wait.capacity);
        verify(selector, atLeastOnce()).invalidateCache();
    }

    @Test
    void saturatedCluster_withoutWaiter_standsAsideAcceleratorBusyAtOnce() {
        when(selector.readState()).thenReturn(List.of(server(32_768)));
        when(selector.pickAndClaimWarm(anyString(), anyLong(), anyLong(), anyLong())).thenReturn(Optional.empty());
        when(selector.pickAndClaim(anyString(), anyLong(), anyLong(), anyLong())).thenReturn(Optional.empty());

        var nfe = assertThrows(NoFitException.class, () -> service(null, null)
                .directChat(request(), true, new RecordingCapacityWait()));

        assertEquals(NoFitException.REASON_ACCELERATOR_BUSY, nfe.reason());
        assertEquals(PREFERRED, nfe.model());
    }

    /** A model no ready server has downloaded and nothing else on offer: no capacity change can place it, so the call fails at once instead of waiting. */
    @Test
    void modelNoServerHas_failsWithoutWaiting() {
        var withoutAny = new ServerState("ollama-a", EP, 1, 0, 0, List.of(), true,
                "2026-10-17T00:00:00Z", 32_768, Map.of(), Map.of());
        when(selector.readState()).thenReturn(List.of(withoutAny));
        when(selector.pickAndClaimWarm(anyString(), anyLong(), anyLong(), anyLong())).thenReturn(Optional.empty());
        when(selector.pickAndClaim(anyString(), anyLong(), anyLong(), anyLong())).thenReturn(Optional.empty());
        var signal = new FakeCapacitySignal();

        var e = assertThrows(IllegalStateException.class, () -> service(new GpuCapacityWaiter(signal, 60, 90), null)
                .directChat(request(), true, new RecordingCapacityWait()));

        assertTrue(e.getMessage().contains(PREFERRED), e.getMessage());
    }

    /** A model no server has is never what a call uses: the call goes to the best model the servers offer, and waits for room for that one. */
    @Test
    void modelNoServerHas_theCallGoesToTheBestAvailableOne() {
        var withoutIt = new ServerState("ollama-a", EP, 1, 0, 0, List.of(), true,
                "2026-10-17T00:00:00Z", 32_768, Map.of(), Map.of("other:8b", 5_000L));
        when(selector.readState()).thenReturn(List.of(withoutIt));
        when(selector.pickAndClaimWarm(anyString(), anyLong(), anyLong(), anyLong())).thenReturn(Optional.empty());
        when(selector.pickAndClaim(anyString(), anyLong(), anyLong(), anyLong())).thenReturn(Optional.empty());
        var signal = new FakeCapacitySignal();

        var nfe = assertThrows(NoFitException.class, () -> service(new GpuCapacityWaiter(signal, 60, 90), null)
                .directChat(request(), true, new RecordingCapacityWait()));

        assertEquals(NoFitException.REASON_ACCELERATOR_BUSY, nfe.reason());
        assertEquals("other:8b", nfe.model());
    }

    @Test
    void callThatCannotWait_standsAsideAcceleratorBusy_evenWithAWaiter() {
        when(selector.readState()).thenReturn(List.of(server(32_768)));
        when(selector.pickAndClaimWarm(anyString(), anyLong(), anyLong(), anyLong())).thenReturn(Optional.empty());
        when(selector.pickAndClaim(anyString(), anyLong(), anyLong(), anyLong())).thenReturn(Optional.empty());

        var nfe = assertThrows(NoFitException.class, () -> service(new GpuCapacityWaiter(new FakeCapacitySignal(), 60, 90), null)
                .directChat(request(), true));

        assertEquals(NoFitException.REASON_ACCELERATOR_BUSY, nfe.reason());
    }

    @Test
    void planMadeAtSelection_isUsedByTheFirstCall() {
        var rig = server(32_768);
        when(selector.readState()).thenReturn(List.of(rig));
        when(selector.pickAndClaimWarm(anyString(), anyLong(), anyLong(), anyLong())).thenReturn(Optional.empty());
        when(selector.pickAndClaimLoading(anyString(), anyLong(), anyLong(), anyLong())).thenReturn(Optional.empty());
        when(selector.pickAndClaim(eq(PREFERRED), anyLong(), anyLong(), anyLong())).thenReturn(Optional.of(pickOn(rig)));
        poolServes(PREFERRED, answering("planned answer"));
        var service = service(null, null);

        service.commitToThread("t-plan", System.currentTimeMillis());
        var result = service.directChat(new ChatService.ChatRequest("conv", "q", null, "t-plan", "q"),
                true, CapacityWait.NONE);

        assertEquals("planned answer", result.response());
        verify(selector, times(1)).pickAndClaim(eq(PREFERRED), anyLong(), anyLong(), anyLong());
        verify(tickets).release(any());
    }

    /** A pick that joined a busy copy without a counted slot, as the weighted cost's queue does. */
    private static Pick queuedPickOn(ServerState p) {
        return new Pick(p, new Ticket("t-queued", p.name(), 512, "test", "2026-09-27T00:00:00Z"),
                ai.kubemoot.agent.modelserver.FitScore.yes(0L, "warm"), true);
    }

    private static ChatService.ChatRequest onThread(String threadId) {
        return new ChatService.ChatRequest("conv", "q", null, threadId, "q");
    }

    @Test
    void queuedPlanMadeAtSelection_isPlacedAgain_andLandsOnAnAlternativeWithAFreeSlot() {
        var rig = server(32_768);
        var queued = queuedPickOn(rig);
        when(selector.readState()).thenReturn(List.of(rig));
        when(selector.pickAndClaimWarm(eq(PREFERRED), anyLong(), anyLong(), anyLong())).thenReturn(Optional.empty());
        when(selector.pickAndClaimWarm(eq(WARM_CANDIDATE), anyLong(), anyLong(), anyLong()))
                .thenReturn(Optional.empty(), Optional.of(pickOn(rig)));
        when(selector.pickAndClaim(eq(PREFERRED), anyLong(), anyLong(), anyLong())).thenReturn(Optional.of(queued));
        poolServes(WARM_CANDIDATE, answering("alternative answer"));
        var service = service(null, candidates(70, 60));

        service.commitToThread("t-queue", System.currentTimeMillis());
        var result = service.directChat(onThread("t-queue"), true, CapacityWait.NONE);

        assertEquals("alternative answer", result.response());
        assertEquals(WARM_CANDIDATE, result.model(), "the slot freed after selection is used");
        assertEquals(List.of(WARM_CANDIDATE + "@ollama-a"), labels(result.modelsUsed()),
                "the result names the model and server the re-planned call ran on, not the preferred model");
        verify(tickets).release(queued.ticket());
        verify(selector, times(1)).pickAndClaim(eq(PREFERRED), anyLong(), anyLong(), anyLong());
    }

    @Test
    void planOwningASlot_isUsedUnchanged_evenWhenAnAlternativeHasRoomAtCallTime() {
        var rig = server(32_768);
        var owned = pickOn(rig);
        when(selector.readState()).thenReturn(List.of(rig));
        when(selector.pickAndClaimWarm(eq(PREFERRED), anyLong(), anyLong(), anyLong())).thenReturn(Optional.of(owned));
        when(selector.pickAndClaimWarm(eq(WARM_CANDIDATE), anyLong(), anyLong(), anyLong()))
                .thenReturn(Optional.of(pickOn(rig)));
        poolServes(PREFERRED, answering("planned answer"));
        var service = service(null, candidates(70, 60));

        service.commitToThread("t-slot", System.currentTimeMillis());
        var result = service.directChat(onThread("t-slot"), true, CapacityWait.NONE);

        assertEquals(PREFERRED, result.model());
        verify(selector, times(1)).pickAndClaimWarm(eq(PREFERRED), anyLong(), anyLong(), anyLong());
        verify(selector, never()).pickAndClaimWarm(eq(WARM_CANDIDATE), anyLong(), anyLong(), anyLong());
    }

    @Test
    void queuedPlan_withStillNoRoomAtCallTime_queuesAsBefore() {
        var rig = server(32_768);
        var atSelection = queuedPickOn(rig);
        var atCall = new Pick(rig, new Ticket("t-queued-2", rig.name(), 512, "test", "2026-09-27T00:00:00Z"),
                ai.kubemoot.agent.modelserver.FitScore.yes(0L, "warm"), true);
        when(selector.readState()).thenReturn(List.of(rig));
        when(selector.pickAndClaimWarm(anyString(), anyLong(), anyLong(), anyLong())).thenReturn(Optional.empty());
        when(selector.pickAndClaim(eq(PREFERRED), anyLong(), anyLong(), anyLong()))
                .thenReturn(Optional.of(atSelection), Optional.of(atCall));
        poolServes(PREFERRED, answering("queued answer"));
        var service = service(null, null);

        service.commitToThread("t-busy", System.currentTimeMillis());
        var result = service.directChat(onThread("t-busy"), true, CapacityWait.NONE);

        assertEquals("queued answer", result.response());
        assertEquals(PREFERRED, result.model());
        verify(tickets).release(atSelection.ticket());
        verify(selector, times(2)).pickAndClaim(eq(PREFERRED), anyLong(), anyLong(), anyLong());
    }

    @Test
    void releasePlan_releasesAnUnusedPlan() {
        var rig = server(32_768);
        when(selector.readState()).thenReturn(List.of(rig));
        when(selector.pickAndClaimWarm(eq(PREFERRED), anyLong(), anyLong(), anyLong())).thenReturn(Optional.of(pickOn(rig)));
        var service = service(null, null);

        service.commitToThread("t-gone", System.currentTimeMillis());
        service.releasePlan("t-gone");

        verify(tickets, times(1)).release(any());
    }

    /** A server like {@link #server} whose models get {@code contextTokens} per request. */
    private static ServerState serverWithContext(long totalVramMiB, long contextTokens) {
        return new ServerState("ollama-a", EP, 1, 0, 0, List.of(WARM_CANDIDATE), true,
                "2026-09-27T00:00:00Z", totalVramMiB, Map.of(WARM_CANDIDATE, 10_000L),
                Map.of(PREFERRED, 20_000L), contextTokens, Map.of());
    }

    @Test
    void promptLargerThanEveryContext_standsAsidePromptTooLarge_withoutWaiting() {
        when(selector.readState()).thenReturn(List.of(serverWithContext(32_768, 1_024)));
        var signal = new FakeCapacitySignal();
        var wait = new RecordingCapacityWait();

        var nfe = assertThrows(NoFitException.class, () -> service(new GpuCapacityWaiter(signal, 60, 90), null)
                .directChat(new ChatService.ChatRequest("conv", "q".repeat(20_000)), true, wait));

        assertEquals(NoFitException.REASON_PROMPT_TOO_LARGE, nfe.reason());
        assertTrue(nfe.predictorReason().contains("1024 tokens"), nfe.predictorReason());
        assertTrue(wait.waiting.isEmpty(), "a prompt that fits no context does not wait");
        assertEquals(0, signal.awaits.get());
    }

    @Test
    void planMadeAtSelection_whoseContextCannotHoldTheRealPrompt_isReleased() {
        // The plan is made for an assumed prompt (~5K tokens) that fits the 8K
        // context; the real prompt (~12K tokens) does not, so the plan is dropped.
        var rig = serverWithContext(32_768, 8_192);
        when(selector.readState()).thenReturn(List.of(rig));
        when(selector.pickAndClaim(eq(PREFERRED), anyLong(), anyLong(), anyLong()))
                .thenReturn(Optional.of(pickOn(rig)), Optional.empty());
        var service = service(null, null);

        service.commitToThread("t-big", System.currentTimeMillis());
        var nfe = assertThrows(NoFitException.class, () -> service.directChat(
                new ChatService.ChatRequest("conv", "q".repeat(40_000), null, "t-big", "q"), true, CapacityWait.NONE));

        assertEquals(NoFitException.REASON_PROMPT_TOO_LARGE, nfe.reason());
        verify(tickets, times(1)).release(any());
        verify(pool, never()).forEndpoint(any(), anyString(), anyString(), any(), anyInt(), any(), any());
    }

    @Test
    void coordinatorCall_promptLargerThanEveryContext_isRefused_notSentToTheStaticEndpoint() {
        when(selector.readState()).thenReturn(List.of(serverWithContext(32_768, 1_024)));

        var nfe = assertThrows(NoFitException.class,
                () -> service(null, null).simpleLlmCallWithTokens("system", "q".repeat(20_000)));

        assertEquals(NoFitException.REASON_PROMPT_TOO_LARGE, nfe.reason());
        verifyNoInteractions(staticModel);
    }

    @Test
    void coordinatorCall_everyAcceleratorBusy_stillFallsBackToTheStaticEndpoint() {
        when(selector.readState()).thenReturn(List.of(serverWithContext(32_768, 32_768)));
        var synthesis = streamingAnswering("synthesis");
        when(pool.streamingForEndpoint(any(), anyString(), anyString(), any(), anyInt(), any(), any()))
                .thenReturn(synthesis);

        var result = service(null, null).simpleLlmCallWithTokens("system", "short");

        assertEquals("synthesis", result.text());
        assertEquals(new ModelUse(PREFERRED, ""), result.modelUse(), "the static endpoint has no server");
        // No server was chosen, so the call goes to the static endpoint, which is Ollama.
        // The agent's own settings apply: its thinking switch is unset here, so null.
        verify(pool).streamingForEndpoint(eq(ai.kubemoot.agent.modelserver.ChatEngines.OLLAMA), anyString(),
                eq(PREFERRED), any(), anyInt(), any(), isNull());
    }

    /** A failed triage call surfaces as before, an UncheckedIOException naming the cause. */
    @Test
    void triage_serverError_surfacesAsUncheckedIOException() throws Exception {
        var server = com.sun.net.httpserver.HttpServer.create(new java.net.InetSocketAddress("127.0.0.1", 0), 0);
        server.createContext("/", exchange -> {
            byte[] body = "{\"error\":{\"message\":\"model 'qwen2.5:32b' not found\"}}"
                    .getBytes(java.nio.charset.StandardCharsets.UTF_8);
            exchange.sendResponseHeaders(404, body.length);
            try (var out = exchange.getResponseBody()) {
                out.write(body);
            }
        });
        server.start();
        try {
            String endpoint = "http://127.0.0.1:" + server.getAddress().getPort();
            var rig = new ServerState("ollama-b", endpoint, 1, 0, 0, List.of(PREFERRED), true,
                    "2026-10-17T00:00:00Z", 32_768, Map.of(PREFERRED, 20_000L), Map.of(PREFERRED, 20_000L),
                    32_768, Map.of());
            when(selector.readState()).thenReturn(List.of(rig));
            when(selector.pickAndClaim(eq(PREFERRED), anyLong(), anyLong(), anyLong()))
                    .thenReturn(Optional.of(pickOn(rig)));
            var realPool = new ai.kubemoot.agent.modelserver.ChatModelPool();
            when(pool.streamingForEndpoint(any(), anyString(), anyString(), any(), anyInt(), any(), any()))
                    .thenAnswer(inv -> realPool.streamingForEndpoint(inv.getArgument(0), inv.getArgument(1),
                            inv.getArgument(2), inv.getArgument(3), inv.getArgument(4), inv.getArgument(5),
                            inv.getArgument(6)));

            var e = assertThrows(java.io.UncheckedIOException.class,
                    () -> service(null, null).triageChatWithTokens("system", "conversation"));

            assertTrue(e.getMessage().startsWith("Triage call failed: "), e.getMessage());
            assertTrue(e.getMessage().contains("not found"), e.getMessage());
        } finally {
            server.stop(0);
        }
    }

    @Test
    void triage_promptLargerThanEveryContext_isRefused() {
        when(selector.readState()).thenReturn(List.of(serverWithContext(32_768, 1_024)));

        var nfe = assertThrows(NoFitException.class,
                () -> service(null, null).triageChat("system", "c".repeat(20_000)));

        assertEquals(NoFitException.REASON_PROMPT_TOO_LARGE, nfe.reason());
        verify(selector, never()).pickAndClaim(anyString(), anyLong(), anyLong(), anyLong());
    }

    @Test
    void triage_isPlacedByTheConfiguredPolicy_andNeverUnloadsModels() {
        when(selector.readState()).thenReturn(List.of(serverWithContext(32_768, 32_768)));
        var asked = new java.util.ArrayList<ai.kubemoot.agent.modelserver.CallPlanner.PlacementRequest>();
        ai.kubemoot.agent.modelserver.PlacementPolicy recording = new ai.kubemoot.agent.modelserver.PlacementPolicy() {
            @Override
            public ai.kubemoot.agent.modelserver.PlacementMode mode() {
                return ai.kubemoot.agent.modelserver.PlacementMode.LEARNED;
            }

            @Override
            public Optional<ai.kubemoot.agent.modelserver.CallPlanner.Placement> place(
                    ai.kubemoot.agent.modelserver.CallPlanner.PlacementRequest r) {
                asked.add(r);
                return Optional.empty();
            }
        };
        var service = service(null, null, new ai.kubemoot.agent.modelserver.CallPlanner(selector, tickets, null, recording));

        // With no placement the call goes to the static endpoint, unreachable in a unit test.
        assertThrows(RuntimeException.class, () -> service.triageChat("system", "c".repeat(7_000)));

        assertEquals(1, asked.size(), "triage must go through the placement policy");
        assertEquals(PREFERRED, asked.get(0).preferred());
        assertTrue(asked.get(0).alternatives().isEmpty(), "triage keeps its own model");
        assertFalse(asked.get(0).mayUnload(), "a triage call never unloads models to make room");
        verify(selector, never()).pickAndClaim(anyString(), anyLong(), anyLong(), anyLong());
    }

    @Test
    void triage_passesThePromptSizeToThePlacement() {
        when(selector.readState()).thenReturn(List.of(serverWithContext(32_768, 32_768)));
        when(selector.pickAndClaim(anyString(), anyLong(), anyLong(), anyLong())).thenReturn(Optional.empty());

        // The static triage endpoint is unreachable in a unit test; only the placement matters here.
        assertThrows(RuntimeException.class, () -> service(null, null).triageChat("system", "c".repeat(7_000)));

        verify(selector).pickAndClaim(eq(PREFERRED), anyLong(), anyLong(), eq(2_336L));
    }

    @Test
    void triage_reportsTheTriageModelAndTheServerThatServedIt() throws Exception {
        var server = com.sun.net.httpserver.HttpServer.create(
                new java.net.InetSocketAddress("127.0.0.1", 0), 0);
        server.createContext("/v1/chat/completions", exchange -> {
            String chunk = "{\"id\":\"1\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"m\",";
            byte[] body = ("data: " + chunk + "\"choices\":[{\"index\":0,\"delta\":{\"content\":\"CONTRIBUTE\"},"
                    + "\"finish_reason\":\"stop\"}]}\n\n"
                    + "data: " + chunk + "\"choices\":[],\"usage\":{\"prompt_tokens\":7,\"completion_tokens\":1,"
                    + "\"total_tokens\":8}}\n\n"
                    + "data: [DONE]\n\n").getBytes(java.nio.charset.StandardCharsets.UTF_8);
            exchange.getResponseHeaders().add("Content-Type", "text/event-stream");
            exchange.sendResponseHeaders(200, body.length);
            try (var out = exchange.getResponseBody()) {
                out.write(body);
            }
        });
        server.start();
        try {
            String endpoint = "http://127.0.0.1:" + server.getAddress().getPort();
            var rig = new ServerState("ollama-b", endpoint, 1, 0, 0, List.of(PREFERRED), true,
                    "2026-09-27T00:00:00Z", 32_768, Map.of(PREFERRED, 20_000L), Map.of(PREFERRED, 20_000L),
                    32_768, Map.of());
            when(selector.readState()).thenReturn(List.of(rig));
            when(selector.pickAndClaim(eq(PREFERRED), anyLong(), anyLong(), anyLong()))
                    .thenReturn(Optional.of(pickOn(rig)));
            var realPool = new ai.kubemoot.agent.modelserver.ChatModelPool();
            when(pool.streamingForEndpoint(any(), anyString(), anyString(), any(), anyInt(), any(), any()))
                    .thenAnswer(inv -> realPool.streamingForEndpoint(inv.getArgument(0), inv.getArgument(1),
                            inv.getArgument(2), inv.getArgument(3), inv.getArgument(4), inv.getArgument(5),
                            inv.getArgument(6)));

            var result = service(null, null).triageChatWithTokens("system", "conversation");

            assertEquals("CONTRIBUTE", result.text());
            assertEquals(7, result.inputTokens());
            assertEquals(PREFERRED + "@ollama-b", result.modelUse().label());
            assertEquals("algorithm", result.modelUse().call().policy(), "triage is placed and explained like any call");
            assertEquals("triage", result.modelUse().call().snapshot(true).get("work"));
            assertEquals(PREFERRED, service(null, null).getTriageModelId(),
                    "with no triage model configured, triage runs on the agent's model");
        } finally {
            server.stop(0);
        }
    }

    @Test
    void planAtSelection_isSizedFromTheConversation() {
        var rig = serverWithContext(32_768, 32_768);
        when(selector.readState()).thenReturn(List.of(rig));
        var tokens = org.mockito.ArgumentCaptor.forClass(Long.class);
        when(selector.pickAndClaim(eq(PREFERRED), anyLong(), anyLong(), tokens.capture())).thenReturn(Optional.empty());
        var service = service(null, null);

        service.commitToThread("t-small", System.currentTimeMillis(), "short question");
        service.commitToThread("t-large", System.currentTimeMillis(), "c".repeat(70_000));

        service.commitToThread("t-unknown", System.currentTimeMillis(), null);
        service.commitToThread("t-empty", System.currentTimeMillis(), "");

        var sizes = tokens.getAllValues();
        assertEquals(4, sizes.size(), sizes.toString());
        assertTrue(sizes.get(0) < 1_000, "a short conversation plans a small prompt: " + sizes);
        assertEquals(5_334L, sizes.get(2), "an unknown conversation plans the 16,000-character default");
        assertTrue(sizes.get(3) <= sizes.get(0), "an empty conversation plans no more than a short one: " + sizes);
        assertTrue(sizes.get(1) >= 20_000, "a 70,000-character conversation plans ~20K tokens: " + sizes);
    }

    @Test
    void aCallIsPlannedWithWhatTheAgentsCallsOfItsKindHaveGenerated() {
        history = mock(ai.kubemoot.agent.modelserver.PerformanceHistory.class);
        when(history.expectedOutputTokens(PREFERRED, "triage")).thenReturn(250L);
        when(history.expectedOutputTokens(PREFERRED, "tool-turn")).thenReturn(900L);
        when(selector.readState()).thenReturn(List.of(serverWithContext(32_768, 32_768)));
        var asked = new java.util.ArrayList<ai.kubemoot.agent.modelserver.CallPlanner.PlacementRequest>();
        var recording = new ai.kubemoot.agent.modelserver.PlacementPolicy() {
            @Override
            public ai.kubemoot.agent.modelserver.PlacementMode mode() {
                return ai.kubemoot.agent.modelserver.PlacementMode.ALGORITHM;
            }

            @Override
            public Optional<ai.kubemoot.agent.modelserver.CallPlanner.Placement> place(
                    ai.kubemoot.agent.modelserver.CallPlanner.PlacementRequest r) {
                asked.add(r);
                return Optional.empty();
            }
        };
        var service = service(null, null, new ai.kubemoot.agent.modelserver.CallPlanner(selector, tickets, null, recording));

        assertThrows(RuntimeException.class, () -> service.triageChat("system", "c".repeat(700)));
        assertThrows(RuntimeException.class, () -> service.directChat(request(), true, CapacityWait.NONE));

        assertEquals(List.of(250L, 900L), asked.stream()
                .map(r -> r.outputTokens().applyAsLong(PREFERRED)).sorted().toList(),
                "triage and the tool loop each plan the length of their own kind");
        assertEquals(0L, asked.get(0).outputTokens().applyAsLong("a model with no history"));
    }

    // ---- the placement service cannot answer ----

    /** A placement that cannot reach the service, and last placed the preferred model on {@code lastKnown}. */
    private static ai.kubemoot.agent.modelserver.CallPlacement unreachableService(String lastKnown) {
        var placement = mock(ai.kubemoot.agent.modelserver.CallPlacement.class);
        when(placement.place(any())).thenThrow(new ai.kubemoot.agent.modelserver.PlacementUnavailableException(
                "placement service unreachable: connection refused"));
        when(placement.lastKnownServer(PREFERRED)).thenReturn(Optional.ofNullable(lastKnown));
        return placement;
    }

    @Test
    void serviceDown_theCallRunsOnTheLastKnownServer_andSaysSo() {
        var rig = new ServerState("ollama-a", EP, 1, 0, 0, List.of(PREFERRED), true, "2026-09-27T00:00:00Z",
                32_768, Map.of(PREFERRED, 20_000L), Map.of());
        when(selector.readState()).thenReturn(List.of(rig));
        poolServes(PREFERRED, answering("from the last-known server"));
        var placement = unreachableService("ollama-a");

        var result = service(null, null, placement).directChat(request(), true, CapacityWait.NONE);

        assertEquals("from the last-known server", result.response());
        assertEquals("ollama-a", result.serverName());
        assertTrue(result.pickReason().startsWith("placement service unavailable (degraded)"),
                "the signal says the call was placed without the service, was " + result.pickReason());
        assertTrue(result.pickReason().contains("last-known server ollama-a"));
        verify(placement, never()).releaseTicket(any());
        verifyNoInteractions(staticModel);
    }

    @Test
    void serviceDown_withNoLastKnownServer_theCallRunsOnTheDeclaredEndpoint_andSaysSo() {
        poolServesAnyEndpoint(answering("from the declared server"));
        when(selector.readState()).thenReturn(List.of(server(32_768)));
        var placement = unreachableService(null);

        var result = service(null, null, placement).directChat(request(), true, CapacityWait.NONE);

        assertEquals("from the declared server", result.response());
        assertEquals("", result.serverName());
        assertTrue(result.pickReason().contains("placement service unavailable (degraded)"));
        assertTrue(result.pickReason().contains("declared server"));
    }

    @Test
    void serviceDown_aLastKnownServerThatIsGoneIsNotUsed() {
        poolServesAnyEndpoint(answering("from the declared server"));
        var elsewhere = new ServerState("ollama-b", EP, 1, 0, 0, List.of(PREFERRED), true, "2026-09-27T00:00:00Z",
                32_768, Map.of(PREFERRED, 20_000L), Map.of());
        when(selector.readState()).thenReturn(List.of(elsewhere));
        var placement = unreachableService("ollama-a");

        var result = service(null, null, placement).directChat(request(), true, CapacityWait.NONE);

        assertEquals("", result.serverName());
        assertTrue(result.pickReason().contains("declared server"));
    }

    @Test
    void serviceDown_theOutcomeOfTheDegradedCallIsStillReported() {
        var rig = new ServerState("ollama-a", EP, 1, 0, 0, List.of(PREFERRED), true, "2026-09-27T00:00:00Z",
                32_768, Map.of(PREFERRED, 20_000L), Map.of());
        when(selector.readState()).thenReturn(List.of(rig));
        poolServes(PREFERRED, answering("ok"));
        var placement = unreachableService("ollama-a");

        service(null, null, placement).directChat(request(), true, CapacityWait.NONE);

        verify(placement).recordOutcome(eq("ollama-a"), eq(PREFERRED), anyLong(), eq(true),
                eq(new ai.kubemoot.agent.modelserver.CallUsage(10, 5)));
    }

    @Test
    void serviceDown_aCallOnTheDeclaredEndpointStillReportsItsUsageAfterwards() {
        poolServesAnyEndpoint(answering("from the declared server"));
        when(selector.readState()).thenReturn(List.of(server(32_768)));
        var placement = unreachableService(null);

        service(null, null, placement).directChat(request(), true, CapacityWait.NONE);

        verify(placement).recordUnplacedUsage(anyLong(), eq(true),
                eq(new ai.kubemoot.agent.modelserver.CallUsage(10, 5)));
        verify(placement, never()).recordOutcome(anyString(), any(), anyLong(), anyBoolean(), any());
    }

    @Test
    void aTriageCallOnTheStaticEndpointStillReportsItsUsageAfterwards() {
        when(selector.readState()).thenReturn(List.of());
        var answering = streamingAnswering("x");
        when(pool.streamingForEndpoint(any(), anyString(), anyString(), any(), anyInt(), any(), any()))
                .thenReturn(answering);
        var placement = mock(ai.kubemoot.agent.modelserver.CallPlacement.class);

        service(null, null, placement).triageChatWithTokens("system", "conversation");

        verify(placement).recordUnplacedUsage(anyLong(), eq(true),
                eq(new ai.kubemoot.agent.modelserver.CallUsage(10, 5)));
    }

    @Test
    void aTriageCallThatFailsOnTheStaticEndpointReportsItsDurationWithNoTokens() {
        when(selector.readState()).thenReturn(List.of());
        var broken = mock(StreamingChatModel.class);
        doAnswer(inv -> {
            StreamingChatResponseHandler handler = inv.getArgument(1);
            handler.onError(new IllegalStateException("endpoint down"));
            return null;
        }).when(broken).chat(any(ChatRequest.class), any(StreamingChatResponseHandler.class));
        when(pool.streamingForEndpoint(any(), anyString(), anyString(), any(), anyInt(), any(), any()))
                .thenReturn(broken);
        var placement = mock(ai.kubemoot.agent.modelserver.CallPlacement.class);
        var chat = service(null, null, placement);

        assertThrows(java.io.UncheckedIOException.class, () -> chat.triageChatWithTokens("system", "conversation"));

        verify(placement).recordUnplacedUsage(anyLong(), eq(false), eq(ai.kubemoot.agent.modelserver.CallUsage.NONE));
    }

    @Test
    void reportedUsage_isTheServersOwnCounts() {
        assertEquals(new ai.kubemoot.agent.modelserver.CallUsage(120, 30), ChatService.reportedUsage(120, 30));
        assertTrue(ChatService.reportedUsage(120, 0).reported());
    }

    @Test
    void reportedUsage_aCountTheServerDidNotReportAddsNothing() {
        assertEquals(ai.kubemoot.agent.modelserver.CallUsage.NONE, ChatService.reportedUsage(0, 0));
        assertFalse(ChatService.reportedUsage(0, 0).reported());
        assertEquals(ai.kubemoot.agent.modelserver.CallUsage.NONE, ChatService.reportedUsage(-5, -1),
                "a negative count is no count");
    }
}
