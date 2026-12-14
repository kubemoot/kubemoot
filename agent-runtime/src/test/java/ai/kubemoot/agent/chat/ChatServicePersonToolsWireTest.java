package ai.kubemoot.agent.chat;

import ai.kubemoot.agent.config.AgentProperties;
import ai.kubemoot.agent.gateway.GatewayClient;
import ai.kubemoot.agent.mcp.McpClientService;
import ai.kubemoot.agent.nats.AgentHeartbeatService;
import ai.kubemoot.agent.nats.DiscussionOrchestrator;
import ai.kubemoot.agent.rag.RagClient;
import ai.kubemoot.agent.requester.Caller;
import ai.kubemoot.agent.requester.Principal;
import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import com.sun.net.httpserver.HttpServer;
import dev.langchain4j.agent.tool.ToolSpecification;
import dev.langchain4j.data.message.AiMessage;
import dev.langchain4j.model.chat.ChatModel;
import dev.langchain4j.model.chat.request.ChatRequest;
import dev.langchain4j.model.chat.response.ChatResponse;
import dev.langchain4j.model.output.TokenUsage;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import org.mockito.AdditionalAnswers;
import org.mockito.ArgumentCaptor;

import java.io.IOException;
import java.net.InetSocketAddress;
import java.nio.charset.StandardCharsets;
import java.util.List;
import java.util.Optional;
import java.util.concurrent.atomic.AtomicInteger;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.mockito.ArgumentMatchers.anyString;
import static org.mockito.Mockito.doReturn;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.when;

/**
 * Alice and bob ask the same agent. The gateway is a fake that lists tools by the principal in the
 * body, as a gateway whose server answers {@code tools/list} per token would; the tool client, the
 * gateway client and the chat service are the real ones. Each turn's tool list, read from the model
 * request, matches the person, and a second turn by the same person does not ask the gateway again.
 */
class ChatServicePersonToolsWireTest {

    private static final String ALICE = "alice-principal-id";
    private static final String BOB = "bob-principal-id";
    private static final ObjectMapper MAPPER = new ObjectMapper();

    private HttpServer gateway;
    private final AtomicInteger personAsks = new AtomicInteger();
    private ArgumentCaptor<ChatRequest> sent;
    private ChatService service;

    @BeforeEach
    void start() throws Exception {
        gateway = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        gateway.createContext("/admin/tools", exchange -> answer(exchange, tools(true, true)));
        gateway.createContext("/tools/for-caller", exchange -> {
            personAsks.incrementAndGet();
            JsonNode asked = MAPPER.readTree(exchange.getRequestBody());
            boolean alice = ALICE.equals(asked.path("principalId").asText());
            answer(exchange, tools(alice, true));
        });
        gateway.start();
        var chatModel = mock(ChatModel.class);
        var response = mock(ChatResponse.class);
        when(response.aiMessage()).thenReturn(new AiMessage("answer"));
        when(response.tokenUsage()).thenReturn(new TokenUsage(10, 5));
        sent = ArgumentCaptor.forClass(ChatRequest.class);
        when(chatModel.chat(sent.capture())).thenReturn(response);

        var base = ChatServiceToolLoopTest.stubProperties(3, "tooler");
        var props = mock(AgentProperties.class, AdditionalAnswers.delegatesTo(base));
        var gatewayProps = mock(AgentProperties.Gateway.class);
        when(gatewayProps.enabled()).thenReturn(true);
        when(gatewayProps.endpoint()).thenReturn(Optional.of("http://127.0.0.1:" + gateway.getAddress().getPort()));
        doReturn(gatewayProps).when(props).gateway();
        doReturn(Optional.empty()).when(props).mcpServers();
        var mcp = new McpClientService(props);
        var field = McpClientService.class.getDeclaredField("gatewayClient");
        field.setAccessible(true);
        field.set(mcp, new GatewayClient(props, MAPPER, ai.kubemoot.agent.mcp.McpClientService.ProxyTools::new));
        mcp.initialize();
        var rag = mock(RagClient.class);
        when(rag.queryForContext(anyString())).thenReturn("");
        service = new ChatService(chatModel, rag, mcp, mock(DiscussionOrchestrator.class), props,
                mock(AgentHeartbeatService.class), MAPPER, null, null, null, null, null, null, null, null, null);
    }

    @AfterEach
    void stop() {
        gateway.stop(0);
    }

    private static String tools(boolean withExpert, boolean withCluster) {
        var out = new StringBuilder("{\"tools\":[");
        out.append("{\"name\":\"search\",\"description\":\"s\",\"serverName\":\"oreilly\",\"perPerson\":true}");
        if (withExpert) {
            out.append(",{\"name\":\"ask_experts\",\"description\":\"a\",\"serverName\":\"oreilly\",\"perPerson\":true}");
        }
        if (withCluster) {
            out.append(",{\"name\":\"get_pods\",\"description\":\"p\",\"serverName\":\"cluster\"}");
        }
        return out.append("]}").toString();
    }

    private static void answer(com.sun.net.httpserver.HttpExchange exchange, String json) throws IOException {
        byte[] bytes = json.getBytes(StandardCharsets.UTF_8);
        exchange.getResponseHeaders().set("Content-Type", "application/json");
        exchange.sendResponseHeaders(200, bytes.length);
        exchange.getResponseBody().write(bytes);
        exchange.close();
    }

    private static Caller person(String conversation, String id) {
        return new Caller(conversation, new Principal("subscriber", "oidc", id, null));
    }

    private List<String> turnFor(Caller caller) {
        service.directChat(new ChatService.ChatRequest("conv", "tell me", null, null, null, null, caller), true);
        return sent.getValue().toolSpecifications().stream().map(ToolSpecification::name).sorted().toList();
    }

    @Test
    void eachPersonsTurnOffersWhatTheGatewayListedForThem() {
        assertEquals(List.of("ask_experts", "get_pods", "search"), turnFor(person("conv-alice", ALICE)));
        assertEquals(List.of("get_pods", "search"), turnFor(person("conv-bob", BOB)));
    }

    @Test
    void aTurnWithNoPersonGetsTheSharedListAndAsksNoOne() {
        assertEquals(List.of("ask_experts", "get_pods", "search"), turnFor(null));
        assertEquals(0, personAsks.get());
    }

    @Test
    void theGatewayIsAskedOncePerPersonAndConversationWithinTheMinute() {
        turnFor(person("conv-bob", BOB));
        turnFor(person("conv-bob", BOB));
        turnFor(person("conv-bob", BOB));

        assertEquals(1, personAsks.get(), "the common case adds no round trip to a turn");
    }

    @Test
    void anUnreachableGatewayOffersNoToolOfAServerThatListsPerPerson() {
        var caller = person("conv-bob", BOB);
        gateway.removeContext("/tools/for-caller");

        assertEquals(List.of("get_pods"), turnFor(caller),
                "a failed ask is not answered with the shared list's per-person tools");
    }
}
