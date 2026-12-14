package ai.kubemoot.agent.chat;

import ai.kubemoot.agent.mcp.McpClientService;
import ai.kubemoot.agent.modelserver.ChatModelPool;
import ai.kubemoot.agent.modelserver.NoModelAvailableException;
import ai.kubemoot.agent.modelserver.Pick;
import ai.kubemoot.agent.modelserver.ServerSelector;
import ai.kubemoot.agent.modelserver.ServerState;
import ai.kubemoot.agent.modelserver.Ticket;
import ai.kubemoot.agent.modelserver.TicketManager;
import ai.kubemoot.agent.nats.AgentHeartbeatService;
import ai.kubemoot.agent.nats.DiscussionOrchestrator;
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
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.ArgumentMatchers.anyInt;
import static org.mockito.ArgumentMatchers.anyLong;
import static org.mockito.ArgumentMatchers.anyString;
import static org.mockito.ArgumentMatchers.eq;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.never;
import static org.mockito.Mockito.verify;
import static org.mockito.Mockito.when;

/**
 * The model a call uses comes from placement, over what the servers offer. A coordinator-only crew whose
 * only model is qwen3:8b answers with qwen3:8b whether the agent was bound to no model or to one no server
 * has, and no call asks a server for a model name it does not have. With no model on any server, the call
 * fails with the named cause. The scheduler (ServerSelector) is mocked; ChatService's choice is real.
 */
class ChatServiceBoundModelTest {

    private static final String OFFERED = "qwen3:8b";
    private static final String DEFAULT_NAME = "qwen3:32b";
    private static final String BOUND_ENDPOINT = "http://localhost:11434";
    private static final String EP = "http://ollama-laptop:11434";
    private static final ObjectMapper MAPPER = new ObjectMapper();

    private ServerSelector selector;
    private ChatModelPool pool;
    private TicketManager tickets;

    @BeforeEach
    void setUp() {
        selector = mock(ServerSelector.class);
        pool = mock(ChatModelPool.class);
        tickets = mock(TicketManager.class);
        var driver = new ai.kubemoot.agent.modelserver.OllamaDriver(null);
        when(selector.driver()).thenReturn(driver);
        when(selector.driverFor(any())).thenReturn(driver);
    }

    /** ollama-laptop: qwen3:8b loaded and ready. */
    private static ServerState laptop(boolean ready) {
        return new ServerState("ollama-laptop", EP, 1, 0, 0, List.of(OFFERED), ready, "2026-12-06T00:00:00Z", 8_192,
                Map.of(OFFERED, 5_000L), Map.of(), 0L, Map.of(), Map.of());
    }

    private void serverOffers(ServerState server) {
        when(selector.readState()).thenReturn(List.of(server));
        var pick = new Pick(server, new Ticket("t-1", server.name(), 512, "test", "2026-12-06T00:00:00Z"));
        when(selector.pickAndClaimWarm(eq(OFFERED), anyLong(), anyLong(), anyLong())).thenReturn(Optional.of(pick));
        when(selector.pickAndClaimWarm(anyString(), anyLong(), anyLong(), anyLong())).thenAnswer(inv ->
                OFFERED.equals(inv.getArgument(0)) ? Optional.of(pick) : Optional.empty());
    }

    private ChatService service(String boundModel) {
        var mcp = mock(McpClientService.class);
        when(mcp.getToolSpecifications()).thenReturn(Map.of());
        return new ChatService(mock(ChatModel.class), mock(RagClient.class), mcp, mock(DiscussionOrchestrator.class),
                ChatServiceToolLoopTest.stubProperties(3, "coordinator", boundModel),
                mock(AgentHeartbeatService.class), MAPPER, selector, pool, null, tickets, null,
                null, null, null, null);
    }

    private void poolServes(String text) {
        var streaming = mock(StreamingChatModel.class);
        var streamed = ChatResponse.builder().aiMessage(new AiMessage(text)).tokenUsage(new TokenUsage(10, 5)).build();
        org.mockito.Mockito.doAnswer(inv -> {
            StreamingChatResponseHandler handler = inv.getArgument(1);
            handler.onPartialResponse(text);
            handler.onCompleteResponse(streamed);
            return null;
        }).when(streaming).chat(any(ChatRequest.class), any(StreamingChatResponseHandler.class));
        var blocking = mock(ChatModel.class);
        var response = mock(ChatResponse.class);
        when(response.aiMessage()).thenReturn(new AiMessage(text));
        when(response.tokenUsage()).thenReturn(new TokenUsage(10, 5));
        when(blocking.chat(any(ChatRequest.class))).thenReturn(response);
        when(pool.forEndpoint(any(), anyString(), anyString(), any(), anyInt(), any(), any())).thenReturn(blocking);
        when(pool.streamingForEndpoint(any(), anyString(), anyString(), any(), anyInt(), any(), any()))
                .thenReturn(streaming);
    }

    @Test
    void anAgentBoundToNoModelAnswersWithTheOnlyModelTheServerOffers() {
        serverOffers(laptop(true));
        poolServes("hello");

        var result = service("unset").simpleLlmCallWithTokens("system", "question");

        assertEquals(OFFERED, result.modelUse().model());
        verify(pool).streamingForEndpoint(any(), eq(EP), eq(OFFERED), any(), anyInt(), any(), any());
        verify(pool, never()).streamingForEndpoint(any(), anyString(), eq("unset"), any(), anyInt(), any(), any());
    }

    @Test
    void aBoundModelNoServerHasNeverReachesAServer() {
        serverOffers(laptop(true));
        poolServes("hello");

        var result = service(DEFAULT_NAME).simpleLlmCallWithTokens("system", "question");

        assertEquals(OFFERED, result.modelUse().model(), "the call goes to the best available model");
        verify(pool, never()).streamingForEndpoint(any(), anyString(), eq(DEFAULT_NAME), any(), anyInt(), any(), any());
        verify(pool, never()).forEndpoint(any(), anyString(), eq(DEFAULT_NAME), any(), anyInt(), any(), any());
    }

    @Test
    void theTriageCallAlsoFollowsPlacementWhenItsModelIsNotOffered() {
        serverOffers(laptop(true));
        poolServes("{}");

        var result = service(DEFAULT_NAME).triageChatWithTokens("system", "conversation");

        assertEquals(OFFERED, result.modelUse().model());
        verify(pool, never()).streamingForEndpoint(any(), anyString(), eq(DEFAULT_NAME), any(), anyInt(), any(), any());
    }

    @Test
    void noModelOnAnyServerFailsWithTheNamedCause() {
        serverOffers(laptop(false));

        var failure = assertThrows(RuntimeException.class, () -> service("unset").simpleLlmCallWithTokens("s", "q"));

        assertTrue(NoModelAvailableException.causes(failure), "failure: " + failure);
        assertTrue(failure.getMessage().contains("no model server can serve this crew right now"));
        verify(pool, never()).streamingForEndpoint(any(), anyString(), anyString(), any(), anyInt(), any(), any());
    }

    // ---- readiness unknown --------------------------------------------------------------------

    /** The state of the servers cannot be read, as with no placement service: nothing is known unready. */
    private void readinessIsUnknown() {
        when(selector.readState()).thenReturn(List.of());
        when(selector.lastReadError()).thenReturn(Optional.of(
                "java.io.IOException: no placement service is configured, so the call runs on the model server this agent is bound to"));
    }

    private ChatService serviceWithProber(String boundModel, ai.kubemoot.agent.modelserver.StaticEndpointProber prober) {
        var mcp = mock(McpClientService.class);
        when(mcp.getToolSpecifications()).thenReturn(Map.of());
        return new ChatService(mock(ChatModel.class), mock(RagClient.class), mcp, mock(DiscussionOrchestrator.class),
                ChatServiceToolLoopTest.stubProperties(3, "coordinator", boundModel),
                mock(AgentHeartbeatService.class), MAPPER, selector, pool, null, tickets, prober,
                null, null, null, null);
    }

    @Test
    void withNoPlacementServiceTheCallRunsOnTheBoundServerWhenTheEndpointDoesNotListTheModelOrDoesNotAnswer() {
        for (var serving : List.of(ai.kubemoot.agent.modelserver.StaticEndpointProber.Serving.NOT_LISTED,
                ai.kubemoot.agent.modelserver.StaticEndpointProber.Serving.UNREACHABLE)) {
            setUp();
            readinessIsUnknown();
            var prober = mock(ai.kubemoot.agent.modelserver.StaticEndpointProber.class);
            when(prober.serves(anyString(), anyString())).thenReturn(serving);
            poolServes("hello");

            var result = serviceWithProber(OFFERED, prober).simpleLlmCallWithTokens("system", "question");

            assertEquals(OFFERED, result.modelUse().model(), serving + ": unknown readiness is not 'no ready server'");
            verify(pool).streamingForEndpoint(any(), eq(BOUND_ENDPOINT), eq(OFFERED), any(), anyInt(), any(), any());
        }
    }

    @Test
    void withNoPlacementServiceTheCallRunsOnTheEndpointThatListsTheModel() {
        readinessIsUnknown();
        var prober = mock(ai.kubemoot.agent.modelserver.StaticEndpointProber.class);
        when(prober.serves(anyString(), eq(OFFERED)))
                .thenReturn(ai.kubemoot.agent.modelserver.StaticEndpointProber.Serving.SERVES);
        poolServes("hello");

        var result = serviceWithProber(OFFERED, prober).simpleLlmCallWithTokens("system", "question");

        assertEquals(OFFERED, result.modelUse().model());
        verify(prober).serves(anyString(), eq(OFFERED));
        verify(pool).streamingForEndpoint(any(), anyString(), eq(OFFERED), any(), anyInt(), any(), any());
    }

    @Test
    void aStateReadFailureFiltersNothingAndTheCallGoesThrough() {
        readinessIsUnknown();
        poolServes("hello");

        var result = service(OFFERED).triageChatWithTokens("system", "conversation");

        assertEquals(OFFERED, result.modelUse().model());
    }
}
