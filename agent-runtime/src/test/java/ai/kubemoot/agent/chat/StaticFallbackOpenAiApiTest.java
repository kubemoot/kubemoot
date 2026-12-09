package ai.kubemoot.agent.chat;

import ai.kubemoot.agent.config.AgentProperties;
import ai.kubemoot.agent.mcp.McpClientService;
import ai.kubemoot.agent.modelserver.ChatModelPool;
import ai.kubemoot.agent.modelserver.StaticChatModel;
import ai.kubemoot.agent.nats.AgentHeartbeatService;
import ai.kubemoot.agent.nats.DiscussionOrchestrator;
import ai.kubemoot.agent.rag.RagClient;
import com.fasterxml.jackson.databind.ObjectMapper;
import com.sun.net.httpserver.HttpServer;
import dev.langchain4j.data.message.UserMessage;
import dev.langchain4j.model.chat.request.ChatRequest;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;

import java.io.IOException;
import java.net.InetSocketAddress;
import java.nio.charset.StandardCharsets;
import java.time.Duration;
import java.util.List;
import java.util.Map;
import java.util.Optional;
import java.util.concurrent.CopyOnWriteArrayList;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.when;

/**
 * The static fallback model speaks the OpenAI-compatible API, not an engine-native one: the model
 * injected into ChatService and the static (degraded) pick both call {@code /v1/chat/completions} on
 * the static endpoint, for an Ollama and for a vLLM-compatible server, and no Ollama client class is
 * on the classpath. A stub OpenAI-compatible server stands in for both engines.
 */
class StaticFallbackOpenAiApiTest {

    private HttpServer server;
    private final List<String> paths = new CopyOnWriteArrayList<>();
    private final List<String> bodies = new CopyOnWriteArrayList<>();

    @BeforeEach
    void startStub() throws IOException {
        server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        server.createContext("/", exchange -> {
            paths.add(exchange.getRequestMethod() + " " + exchange.getRequestURI().getPath());
            String body = new String(exchange.getRequestBody().readAllBytes(), StandardCharsets.UTF_8);
            bodies.add(body);
            boolean stream = body.matches("(?s).*\"stream\"\\s*:\\s*true.*");
            String answer = stream ? sse() : json();
            byte[] bytes = answer.getBytes(StandardCharsets.UTF_8);
            exchange.getResponseHeaders().add("Content-Type", stream ? "text/event-stream" : "application/json");
            exchange.sendResponseHeaders(200, bytes.length);
            exchange.getResponseBody().write(bytes);
            exchange.close();
        });
        server.start();
    }

    @AfterEach
    void stopStub() {
        server.stop(0);
    }

    private static String json() {
        return "{\"id\":\"1\",\"object\":\"chat.completion\",\"model\":\"m\",\"choices\":[{\"index\":0,"
                + "\"message\":{\"role\":\"assistant\",\"content\":\"pong\"},\"finish_reason\":\"stop\"}],"
                + "\"usage\":{\"prompt_tokens\":3,\"completion_tokens\":1,\"total_tokens\":4}}";
    }

    private static String sse() {
        return "data: {\"id\":\"1\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,"
                + "\"delta\":{\"role\":\"assistant\",\"content\":\"pong\"},\"finish_reason\":null}]}\n\n"
                + "data: {\"id\":\"1\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,"
                + "\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n"
                + "data: [DONE]\n\n";
    }

    private String endpoint() {
        return "http://127.0.0.1:" + server.getAddress().getPort();
    }

    /** Properties whose static model is {@code model} on the stub, of engine type {@code serverType}. */
    private AgentProperties properties(String serverType, String endpoint, Boolean think) {
        var model = mock(AgentProperties.Model.class);
        when(model.server()).thenReturn(serverType);
        when(model.model()).thenReturn("qwen3:8b");
        when(model.endpoint()).thenReturn(endpoint);
        when(model.temperature()).thenReturn(Optional.empty());
        when(model.maxTokens()).thenReturn(256);
        when(model.think()).thenReturn(Optional.ofNullable(think));
        var props = org.mockito.Mockito.spy(ChatServiceToolLoopTest.stubProperties(3, "coordinator", "qwen3:8b"));
        org.mockito.Mockito.doReturn(model).when(props).model();
        return props;
    }

    @Test
    void theInjectedFallbackModelCallsChatCompletionsOnTheStaticEndpoint() {
        for (String type : List.of("ollama", "vllm", "openai")) {
            paths.clear();
            var model = new StaticChatModel().staticChatModel(new ChatModelPool(),
                    properties(type, endpoint(), null), Duration.ofSeconds(10));

            var answer = model.chat(ChatRequest.builder().messages(UserMessage.from("ping")).build());

            assertEquals("pong", answer.aiMessage().text(), type);
            assertEquals(List.of("POST /v1/chat/completions"), paths, type + " must use the OpenAI-compatible path");
        }
    }

    @Test
    void anEndpointThatAlreadyEndsInV1IsNotDoubled() {
        var model = new StaticChatModel().staticChatModel(new ChatModelPool(),
                properties("ollama", endpoint() + "/v1", null), Duration.ofSeconds(10));

        model.chat(ChatRequest.builder().messages(UserMessage.from("ping")).build());

        assertEquals(List.of("POST /v1/chat/completions"), paths);
    }

    @Test
    void thinkingOffIsSentInTheDeclaredEnginesOwnField() {
        new StaticChatModel().staticChatModel(new ChatModelPool(), properties("ollama", endpoint(), false),
                Duration.ofSeconds(10)).chat(ChatRequest.builder().messages(UserMessage.from("ping")).build());
        new StaticChatModel().staticChatModel(new ChatModelPool(), properties("vllm", endpoint(), false),
                Duration.ofSeconds(10)).chat(ChatRequest.builder().messages(UserMessage.from("ping")).build());

        assertTrue(bodies.get(0).contains("reasoning_effort"), bodies.get(0));
        assertTrue(bodies.get(1).contains("enable_thinking"), bodies.get(1));
    }

    @Test
    void theStaticPickOfAServiceWithNoSchedulerCallsTheStaticEndpointsOpenAiApi() {
        for (String type : List.of("ollama", "vllm")) {
            paths.clear();
            var mcp = mock(McpClientService.class);
            when(mcp.getToolSpecifications()).thenReturn(Map.of());
            var service = new ChatService(mock(dev.langchain4j.model.chat.ChatModel.class), mock(RagClient.class), mcp,
                    mock(DiscussionOrchestrator.class), properties(type, endpoint(), null),
                    mock(AgentHeartbeatService.class), new ObjectMapper(), null, new ChatModelPool(), null, null, null,
                    null, null, null, null);

            var result = service.simpleLlmCallWithTokens("system", "question");

            assertEquals("pong", result.text(), type);
            assertFalse(paths.isEmpty(), type);
            assertTrue(paths.stream().allMatch("POST /v1/chat/completions"::equals), type + ": " + paths);
        }
    }

    @Test
    void noOllamaClientIsOnTheClasspath() {
        assertThrows(ClassNotFoundException.class, () -> Class.forName("dev.langchain4j.model.ollama.OllamaChatModel"));
        assertThrows(ClassNotFoundException.class,
                () -> Class.forName("io.quarkiverse.langchain4j.ollama.OllamaChatLanguageModel"));
    }
}
