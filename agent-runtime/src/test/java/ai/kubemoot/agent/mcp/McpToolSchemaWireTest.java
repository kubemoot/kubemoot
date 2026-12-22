package ai.kubemoot.agent.mcp;

import ai.kubemoot.agent.config.AgentProperties;
import ai.kubemoot.agent.gateway.GatewayClient;
import ai.kubemoot.agent.logging.LogCapture;
import ai.kubemoot.agent.modelserver.ChatEngines;
import ai.kubemoot.agent.modelserver.ChatModelPool;
import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import com.sun.net.httpserver.HttpExchange;
import com.sun.net.httpserver.HttpServer;
import dev.langchain4j.agent.tool.ToolExecutionRequest;
import dev.langchain4j.agent.tool.ToolSpecification;
import dev.langchain4j.data.message.UserMessage;
import dev.langchain4j.model.chat.StreamingChatModel;
import dev.langchain4j.model.chat.request.ChatRequest;
import dev.langchain4j.model.chat.response.ChatResponse;
import dev.langchain4j.model.chat.response.StreamingChatResponseHandler;
import dev.langchain4j.service.tool.ToolExecutor;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.params.ParameterizedTest;
import org.junit.jupiter.params.provider.CsvSource;
import org.junit.jupiter.params.provider.ValueSource;

import java.io.IOException;
import java.net.InetSocketAddress;
import java.nio.charset.StandardCharsets;
import java.time.Duration;
import java.util.List;
import java.util.Map;
import java.util.Optional;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.CopyOnWriteArrayList;
import java.util.concurrent.TimeUnit;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.when;

/**
 * A tool's parameters reach the model as the tool server declared them, read from the request body
 * the model client sends, and the arguments the model answers with reach the tool server with their
 * JSON types.
 */
class McpToolSchemaWireTest {

    private static final ObjectMapper JSON = new ObjectMapper();
    private static final String TOOL = "pods_list";
    private static final String BARE = "no_schema";
    private static final String EMPTY = "no_parameters";
    private static final String SECRET = "do-not-log-this";

    /** The tool's input schema; the last two properties are not JSON objects. */
    private static final String SCHEMA = """
            {"type":"object",
             "properties":{
               "limit":{"type":"integer","description":"Overridden by the gateway","minimum":1,"default":100},
               "ratio":{"type":"number","format":"double"},
               "all":{"type":"boolean","default":false},
               "kinds":{"type":"array","items":{"type":"string","enum":["pod","node"]}},
               "sort":{"type":"string","enum":["name","age"]},
               "selector":{"type":"object","properties":{"key":{"type":"string"},"count":{"type":"integer"}},
                           "required":["key"],"additionalProperties":false},
               "tail":{"type":["integer","null"],"default":null},
               "target":{"$ref":"#/$defs/target"},
               "older":{"type":"array","items":{"$ref":"#/definitions/older"}},
               "tree":{"$ref":"#/$defs/tree"},
               "lost":{"$ref":"#/$defs/nowhere","description":"Points at nothing"},
               "named":{"$ref":"#/$defs/target","description":"Its own words"},
               "odd":{"type":"object","required":true,"default":{"$ref":"kept"},
                      "properties":{"any":true,"required":{"type":"string","required":false}},
                      "anyOf":[true,{"type":"null"}]},
               "anything":true,
               "broken":"do-not-log-this"
             },
             "required":["limit","kinds"],
             "$defs":{"target":{"type":"object","description":"Shared","properties":{"name":{"$ref":"#/$defs/a~1b"}}},
                      "a/b":{"type":"string"},
                      "tree":{"type":"object","properties":{"children":{"type":"array","items":{"$ref":"#/$defs/tree"}}}}},
             "definitions":{"older":{"$ref":"#/definitions/count"},"count":{"type":"integer"}}
            }
            """;

    private static final String TOOLS = """
            {"count":3,"tools":[
              {"name":"pods_list","description":"Lists pods","inputSchema":%s},
              {"name":"no_schema","description":"Takes nothing"},
              {"name":"no_parameters","description":"Takes nothing either","inputSchema":{"type":"object","properties":{}}}
            ]}
            """.formatted(SCHEMA);

    private static final String TOOL_CALL = """
            {"id":"c1","object":"chat.completion","created":1,"model":"m",
             "choices":[{"index":0,"finish_reason":"tool_calls","message":{"role":"assistant","content":null,
               "tool_calls":[{"id":"t1","type":"function","function":{"name":"pods_list",
                 "arguments":"{\\"limit\\": 100, \\"all\\": true, \\"kinds\\": [\\"pod\\"], \\"selector\\": {\\"count\\": 2}}"}}]}}]}
            """;

    private static final String STREAM = """
            data: {"id":"c1","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}

            data: [DONE]

            """;

    private final List<String> modelRequests = new CopyOnWriteArrayList<>();
    private final List<String> toolCalls = new CopyOnWriteArrayList<>();
    private HttpServer server;
    private String endpoint;

    @BeforeEach
    void start() throws IOException {
        server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        server.createContext("/", this::answer);
        server.start();
        endpoint = "http://127.0.0.1:" + server.getAddress().getPort();
    }

    @AfterEach
    void stop() {
        server.stop(0);
    }

    private void answer(HttpExchange exchange) throws IOException {
        String path = exchange.getRequestURI().getPath();
        String body = new String(exchange.getRequestBody().readAllBytes(), StandardCharsets.UTF_8);
        String type = "application/json";
        String reply;
        if (path.endsWith("/admin/tools")) {
            reply = TOOLS;
        } else if (path.endsWith("/call")) {
            toolCalls.add(body);
            reply = "{\"isError\":false,\"content\":\"ok\"}";
        } else {
            modelRequests.add(body);
            boolean stream = JSON.readTree(body).path("stream").asBoolean(false);
            type = stream ? "text/event-stream" : type;
            reply = stream ? STREAM : TOOL_CALL;
        }
        byte[] bytes = reply.getBytes(StandardCharsets.UTF_8);
        exchange.getResponseHeaders().add("Content-Type", type);
        exchange.sendResponseHeaders(200, bytes.length);
        exchange.getResponseBody().write(bytes);
        exchange.close();
    }

    private McpClientService service() {
        var props = mock(AgentProperties.class);
        var gateway = mock(AgentProperties.Gateway.class);
        when(props.gateway()).thenReturn(gateway);
        when(gateway.enabled()).thenReturn(true);
        when(gateway.endpoint()).thenReturn(Optional.of(endpoint));
        when(props.mcpServers()).thenReturn(Optional.empty());
        when(props.enabledTools()).thenReturn(Optional.empty());
        when(props.disabledTools()).thenReturn(Optional.empty());
        var service = new McpClientService(props);
        service.gatewayClient = new GatewayClient(props, JSON, McpClientService.ProxyTools::new);
        service.initialize();
        return service;
    }

    private static ChatRequest request(Map<ToolSpecification, ToolExecutor> tools) {
        return ChatRequest.builder()
                .messages(UserMessage.from("list the pods"))
                .toolSpecifications(List.copyOf(tools.keySet()))
                .build();
    }

    private ChatResponse ask(Map<ToolSpecification, ToolExecutor> tools) {
        return new ChatModelPool().forEndpoint(ChatEngines.forType("vllm"), endpoint, "m", null, 64,
                Duration.ofSeconds(10), null).chat(request(tools));
    }

    private JsonNode sentFunction(String name) throws IOException {
        for (JsonNode tool : JSON.readTree(modelRequests.get(0)).path("tools")) {
            if (name.equals(tool.path("function").path("name").asText())) {
                return tool.path("function");
            }
        }
        throw new AssertionError("tool not sent: " + name);
    }

    private static JsonNode declared() throws IOException {
        return JSON.readTree(SCHEMA);
    }

    @ParameterizedTest
    @ValueSource(strings = {"limit", "ratio", "all", "kinds", "sort", "selector", "tail"})
    void theModelIsSentEachParameterAsTheServerDeclaredIt(String parameter) throws IOException {
        ask(service().getToolSpecifications());

        var sent = sentFunction(TOOL).path("parameters").path("properties").path(parameter);

        assertEquals(declared().path("properties").path(parameter), sent);
    }

    @Test
    void requiredAndDescriptionsAreKept() throws IOException {
        ask(service().getToolSpecifications());

        var function = sentFunction(TOOL);
        var parameters = function.path("parameters");

        assertEquals("Lists pods", function.path("description").asText());
        assertEquals("object", parameters.path("type").asText());
        assertEquals(declared().path("required"), parameters.path("required"));
        assertFalse(modelRequests.get(0).contains("#/"), modelRequests.get(0));
    }

    @ParameterizedTest
    @CsvSource(delimiter = '|', quoteCharacter = '`', value = {
        "target | {'type':'object','description':'Shared','properties':{'name':{'type':'string'}}}",
        "named  | {'type':'object','description':'Its own words','properties':{'name':{'type':'string'}}}",
        "older  | {'type':'array','items':{'type':'integer'}}",
        "tree   | {'type':'object','properties':{'children':{'type':'array','items':{}}}}",
        "lost   | {'description':'Points at nothing'}",
        "odd    | {'type':'object','default':{'$ref':'kept'},'properties':{'any':{},'required':{'type':'string'}},'anyOf':[{},{'type':'null'}]}"})
    void aParameterIsSentWithoutReferencesAndWithOnlyObjectSchemas(String parameter, String expected) throws IOException {
        ask(service().getToolSpecifications());

        assertEquals(JSON.readTree(expected.replace('\'', '"')),
                sentFunction(TOOL).path("parameters").path("properties").path(parameter));
    }

    @Test
    void aPropertyThatIsNotASchemaObjectKeepsTheToolAndIsLoggedOnceWithoutItsContent() throws IOException {
        try (var logs = new LogCapture()) {
            var service = service();
            service.getToolSpecifications();
            ask(service.getToolSpecifications());

            var properties = sentFunction(TOOL).path("parameters").path("properties");
            assertEquals(JSON.createObjectNode(), properties.path("anything"));
            assertEquals(JSON.createObjectNode(), properties.path("broken"));
            assertEquals(15, properties.size());
            var warnings = logs.text().lines().filter(line -> line.contains("broken")).toList();
            assertEquals(1, warnings.size(), logs.text());
            assertTrue(warnings.get(0).contains(TOOL), warnings.get(0));
            assertFalse(logs.text().contains(SECRET), logs.text());
        }
    }

    @Test
    void aToolWithNoSchemaAndOneWithNoPropertiesAreStillOffered() throws IOException {
        ask(service().getToolSpecifications());

        assertTrue(sentFunction(BARE).path("parameters").path("properties").isEmpty());
        assertTrue(sentFunction(EMPTY).path("parameters").path("properties").isEmpty());
    }

    @Test
    void theStreamingClientSendsTheSameToolDefinitions() throws Exception {
        var tools = service().getToolSpecifications();
        ask(tools);
        StreamingChatModel model = new ChatModelPool().streamingForEndpoint(ChatEngines.forType("vllm"), endpoint,
                "m", null, 64, Duration.ofSeconds(10), null);
        var done = new CompletableFuture<ChatResponse>();

        model.chat(request(tools), new StreamingChatResponseHandler() {
            @Override
            public void onPartialResponse(String partial) {
                // only the request body matters here
            }

            @Override
            public void onCompleteResponse(ChatResponse response) {
                done.complete(response);
            }

            @Override
            public void onError(Throwable error) {
                done.completeExceptionally(error);
            }
        });
        done.get(10, TimeUnit.SECONDS);

        assertEquals(JSON.readTree(modelRequests.get(0)).path("tools"),
                JSON.readTree(modelRequests.get(1)).path("tools"));
    }

    @Test
    void theToolServerReceivesTheModelsArgumentsWithTheirJsonTypes() throws IOException {
        var tools = service().getToolSpecifications();
        ToolExecutionRequest call = ask(tools).aiMessage().toolExecutionRequests().get(0);
        var executor = tools.entrySet().stream()
                .filter(e -> e.getKey().name().equals(call.name()))
                .findFirst().orElseThrow().getValue();

        executor.execute(call, "memory");

        var arguments = JSON.readTree(toolCalls.get(0)).path("arguments");
        assertTrue(arguments.path("limit").isInt(), arguments.toString());
        assertEquals(100, arguments.path("limit").intValue());
        assertTrue(arguments.path("all").isBoolean(), arguments.toString());
        assertTrue(arguments.path("kinds").isArray(), arguments.toString());
        assertTrue(arguments.path("selector").path("count").isInt(), arguments.toString());
    }
}
