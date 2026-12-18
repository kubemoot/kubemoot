package ai.kubemoot.agent.chat;

import ai.kubemoot.agent.config.AgentProperties;
import ai.kubemoot.agent.mcp.McpClientService;
import ai.kubemoot.agent.modelserver.AgentIdentity;
import ai.kubemoot.agent.modelserver.CandidatePolicy;
import ai.kubemoot.agent.modelserver.ModelCandidates;
import ai.kubemoot.agent.modelserver.PlacementWire.ModelNeed;
import ai.kubemoot.agent.modelserver.PlacementWire.PlaceRequest;
import ai.kubemoot.agent.modelserver.ServerSelector;
import ai.kubemoot.agent.modelserver.ServerState;
import ai.kubemoot.agent.nats.AgentHeartbeatService;
import ai.kubemoot.agent.nats.DiscussionOrchestrator;
import ai.kubemoot.agent.rag.RagClient;
import com.fasterxml.jackson.databind.ObjectMapper;
import dev.langchain4j.model.chat.ChatModel;
import org.junit.jupiter.api.Test;

import java.util.List;
import java.util.Map;
import java.util.Optional;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.when;

/**
 * The request the agent runtime builds for a call and the request the placement service builds from a caller
 * that names its models and sizes only (the agent sidecar) carry the same footprints and KV needs: the runtime
 * and the service resolve them in one place, and a runtime that goes back to its own copy fails here.
 */
class ChatServicePlacementParityTest {

    private static final String PREFERRED = "qwen2.5:32b";
    private static final String ALTERNATIVE = "qwen2.5:14b";
    private static final int PROMPT_CHARS = 6_000;
    private static final ObjectMapper MAPPER = new ObjectMapper();

    private static ServerState server() {
        return new ServerState("ollama-a", "http://ollama-a:11434", 1, 0, 0, List.of(ALTERNATIVE), true,
                "2026-09-27T00:00:00Z", 48_000, Map.of(ALTERNATIVE, 10_000L), Map.of(PREFERRED, 20_000L));
    }

    private static ChatService service(AgentProperties properties) {
        ServerSelector selector = mock(ServerSelector.class);
        McpClientService mcp = mock(McpClientService.class);
        when(mcp.getToolSpecifications()).thenReturn(Map.of());
        var policy = new CandidatePolicy(MAPPER, Optional.empty(), Optional.empty(),
                CandidatePolicy.DEFAULT_TOLERANCE, 0L, 0L);
        return new ChatService(mock(ChatModel.class), mock(RagClient.class), mcp, mock(DiscussionOrchestrator.class),
                properties, mock(AgentHeartbeatService.class), MAPPER, selector, null, null, null, null, null,
                policy, null, null);
    }

    @Test
    void theRuntimesRequestAndTheServicesFillInOfASidecarShapedRequestAgree() {
        AgentProperties properties = ChatServiceToolLoopTest.stubProperties(3, "tooler");
        List<ServerState> states = List.of(server());
        var ranking = new ModelCandidates.Ranking(PREFERRED, List.of(ALTERNATIVE), Map.of());

        var runtime = service(properties).placementRequest(ranking, states, PROMPT_CHARS, "simple");

        int maxTokens = properties.model().maxTokens();
        var fromWire = new PlaceRequest(new AgentIdentity("ns", "a", "c"), "t", "", "",
                List.of(new ModelNeed(PREFERRED, 0, 0), new ModelNeed(ALTERNATIVE, 0, 0)), 0, true, maxTokens,
                PROMPT_CHARS).toPlacementRequest(states);

        for (String model : List.of(PREFERRED, ALTERNATIVE)) {
            assertEquals(runtime.footprint().applyAsLong(model), fromWire.footprint().applyAsLong(model), model);
            assertEquals(runtime.kv().applyAsLong(model), fromWire.kv().applyAsLong(model), model);
        }
        assertTrue(runtime.kv().applyAsLong(PREFERRED) > 0);
        assertTrue(runtime.footprint().applyAsLong(PREFERRED) > 0);
    }
}
