package kubemoot.ai.mcpgateway.service;

import kubemoot.ai.mcpgateway.authz.TestAuthorizers;
import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import com.sun.net.httpserver.HttpExchange;
import com.sun.net.httpserver.HttpServer;
import kubemoot.ai.mcpgateway.config.McpGatewayProperties;
import kubemoot.ai.mcpgateway.controller.ToolController;
import kubemoot.ai.mcpgateway.controller.ToolController.ToolCallRequest;
import kubemoot.ai.mcpgateway.model.McpMessage;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import org.springframework.web.reactive.function.client.WebClient;
import reactor.core.publisher.Flux;

import java.io.IOException;
import java.io.OutputStream;
import java.net.InetSocketAddress;
import java.nio.charset.StandardCharsets;
import java.time.Duration;
import java.util.List;
import java.util.Map;
import java.util.concurrent.CopyOnWriteArrayList;
import java.util.concurrent.Executors;
import java.util.function.BooleanSupplier;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

/**
 * Tools are keyed by server and name. Two servers that offer one tool name each get only the calls
 * that name them, a bare name both offer is refused, and the prefix a client sees is removed before
 * the call reaches the server.
 */
class ToolScopingTest {

    private static final String SHARED = "oreilly-mcp";
    private static final String PERSON = "oreilly-person-mcp";
    private static final String SEARCH = "search";
    private static final Duration WAIT = Duration.ofSeconds(15);

    private final ObjectMapper mapper = new ObjectMapper();
    private final McpGatewayProperties properties = new McpGatewayProperties();
    private McpClientManager manager;
    private ToolController controller;
    private ToolRouter router;
    private Backend shared;
    private Backend person;

    @BeforeEach
    void start() throws IOException {
        manager = new McpClientManager(properties, WebClient.builder(), mapper);
        controller = new ToolController(manager, null, TestAuthorizers.anyCaller());
        router = new ToolRouter(manager, null, TestAuthorizers.anyCaller());
        shared = new Backend(SHARED, List.of(SEARCH, "shared_only"));
        person = new Backend(PERSON, List.of(SEARCH, "person_only"));
        manager.registerServer(SHARED, shared.url(), "http");
        manager.registerServer(PERSON, person.url(), "http");
        awaitTrue("both servers are listed", () -> manager.getAllTools().size() == 4);
    }

    @AfterEach
    void stop() {
        manager.shutdown();
        shared.stop();
        person.stop();
    }

    private ToolController.ToolCallResponse call(String tool, String server) {
        return controller.callTool(tool, new ToolCallRequest(Map.of(), null, server)).block(WAIT);
    }

    @Test
    void aCallThatNamesAServerReachesThatServerAndNoOther() {
        assertEquals(PERSON + ":" + SEARCH, call(SEARCH, PERSON).content());
        assertEquals(List.of(SEARCH), person.called);
        assertTrue(shared.called.isEmpty(), "the shared-key server saw no call meant for the per-person one");

        assertEquals(SHARED + ":" + SEARCH, call(SEARCH, SHARED).content());
        assertEquals(List.of(SEARCH), shared.called);
        assertEquals(List.of(SEARCH), person.called);
    }

    @Test
    void aBareNameTwoServersOfferIsRefusedAndNoServerIsCalled() {
        var reply = call(SEARCH, null);

        assertTrue(reply.isError());
        assertTrue(reply.content().contains(SHARED) && reply.content().contains(PERSON), reply.content());
        assertTrue(shared.called.isEmpty() && person.called.isEmpty());
    }

    @Test
    void aToolOnlyOneServerOffersIsRoutedBareAndAServerThatDoesNotOfferItRefusesTheCall() {
        assertEquals(PERSON + ":person_only", call("person_only", null).content());

        var wrongServer = call("person_only", SHARED);
        assertTrue(wrongServer.isError());
        assertTrue(wrongServer.content().startsWith("Tool not found"), wrongServer.content());
        assertTrue(shared.called.isEmpty());
    }

    @Test
    void anUnknownServerIsNotFound() {
        var reply = call(SEARCH, "ghost");

        assertTrue(reply.isError());
        assertTrue(reply.content().startsWith("Tool not found"), reply.content());
    }

    @Test
    void theMcpEndpointPrefixesOnlyTheNamesTwoServersShare() {
        @SuppressWarnings("unchecked")
        var result = (Map<String, Object>) router.handleRequest(McpMessage.request(1, "tools/list", Map.of()), TestAuthorizers.BEARER)
            .block(WAIT).result();
        @SuppressWarnings("unchecked")
        var names = ((List<Map<String, Object>>) result.get("tools")).stream().map(t -> (String) t.get("name")).toList();

        assertTrue(names.containsAll(List.of(SHARED + "__" + SEARCH, PERSON + "__" + SEARCH, "shared_only",
            "person_only")), names.toString());
        assertFalse(names.contains(SEARCH), "a name two servers offer is not listed bare");
    }

    @Test
    void thePrefixIsRemovedBeforeTheCallReachesTheServer() {
        var reply = router.handleRequest(McpMessage.request(2, "tools/call",
            Map.of("name", PERSON + "__" + SEARCH, "arguments", Map.of())), TestAuthorizers.BEARER).block(WAIT);

        assertEquals(null, reply.error());
        assertEquals(List.of(SEARCH), person.called, "the server was called by its own tool name");
        assertTrue(shared.called.isEmpty());
    }

    @Test
    void theMcpEndpointRefusesABareNameTwoServersOffer() {
        var reply = router.handleRequest(McpMessage.request(3, "tools/call",
            Map.of("name", SEARCH, "arguments", Map.of())), TestAuthorizers.BEARER).block(WAIT);

        assertEquals(-32602, reply.error().code());
        assertTrue(shared.called.isEmpty() && person.called.isEmpty());
    }

    /** Checks the state on a scheduler tick until it holds, failing when {@code WAIT} passes first. */
    private static void awaitTrue(String what, BooleanSupplier condition) {
        try {
            Flux.interval(Duration.ofMillis(25))
                .filter(tick -> condition.getAsBoolean())
                .next()
                .timeout(WAIT)
                .block();
        } catch (RuntimeException e) {
            throw new AssertionError("Timed out waiting until " + what, e);
        }
    }

    /** A streamable-HTTP MCP server that lists its tools and answers a call with its own name and the tool called. */
    private final class Backend {
        private final String name;
        private final List<String> tools;
        private final HttpServer http;
        final List<String> called = new CopyOnWriteArrayList<>();

        Backend(String name, List<String> tools) throws IOException {
            this.name = name;
            this.tools = tools;
            http = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
            http.createContext("/mcp", this::receive);
            http.setExecutor(Executors.newCachedThreadPool());
            http.start();
        }

        String url() {
            return "http://127.0.0.1:" + http.getAddress().getPort();
        }

        void stop() {
            http.stop(0);
        }

        private void receive(HttpExchange exchange) throws IOException {
            JsonNode request = mapper.readTree(exchange.getRequestBody());
            JsonNode id = request.get("id");
            if (id == null || id.isNull()) {
                exchange.sendResponseHeaders(202, -1);
                exchange.close();
                return;
            }
            String json = mapper.writeValueAsString(
                Map.of("jsonrpc", "2.0", "id", id, "result", resultFor(request)));
            byte[] body = ("event: message\ndata: " + json + "\n\n").getBytes(StandardCharsets.UTF_8);
            exchange.getResponseHeaders().add("Content-Type", "text/event-stream");
            exchange.getResponseHeaders().add("Mcp-Session-Id", "session-" + name);
            exchange.sendResponseHeaders(200, body.length);
            try (OutputStream out = exchange.getResponseBody()) {
                out.write(body);
            }
        }

        private Object resultFor(JsonNode request) {
            return switch (request.path("method").asText()) {
                case "initialize" -> Map.of("protocolVersion", "2024-11-05",
                    "capabilities", Map.of("tools", Map.of("listChanged", true)),
                    "serverInfo", Map.of("name", name, "version", "1"));
                case "tools/list" -> Map.of("tools", tools.stream()
                    .map(n -> Map.of("name", n, "description", n, "inputSchema", Map.of("type", "object")))
                    .toList());
                default -> answer(request.path("params").path("name").asText());
            };
        }

        private Object answer(String tool) {
            called.add(tool);
            return Map.of("content", List.of(Map.of("type", "text", "text", name + ":" + tool)));
        }
    }
}
