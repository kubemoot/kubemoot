package kubemoot.ai.mcpgateway.service;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import com.sun.net.httpserver.HttpExchange;
import com.sun.net.httpserver.HttpServer;
import kubemoot.ai.mcpgateway.config.McpGatewayProperties;
import kubemoot.ai.mcpgateway.controller.ToolController;
import kubemoot.ai.mcpgateway.controller.ToolController.ToolCallRequest;
import kubemoot.ai.mcpgateway.controller.ToolController.ToolCallResponse;
import kubemoot.ai.mcpgateway.model.ServerCredential;
import kubemoot.ai.mcpgateway.model.ServerRegistration;
import kubemoot.ai.mcpgateway.model.ServerRegistration.ServerStatus;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import org.springframework.http.HttpHeaders;
import org.springframework.web.reactive.function.client.WebClient;
import reactor.core.publisher.Mono;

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
import static org.junit.jupiter.api.Assertions.assertNotNull;
import static org.junit.jupiter.api.Assertions.assertTrue;

/**
 * A server registered to take a crew's projected token is called with the token the calling agent presented, on
 * a session of its own and with no other credential. A call that carries none is refused without an upstream
 * call, and a server that was not registered for it never sees the token.
 */
class CrewTokenTest {

    private static final String CREW_TOKEN = "crew.projected.token";
    private static final String OTHER_SECRET = "Bearer registered-secret";
    private static final String HEADER = "X-Kubemoot-Crew-Token";

    /** One tools/call a backend received. */
    private record Seen(String method, String authorization) { }

    private final ObjectMapper mapper = new ObjectMapper().findAndRegisterModules();
    private final List<Seen> doorCalls = new CopyOnWriteArrayList<>();
    private final List<Seen> plainCalls = new CopyOnWriteArrayList<>();
    private McpClientManager manager;
    private ToolController controller;
    private HttpServer door;
    private HttpServer plain;

    @BeforeEach
    void start() throws IOException {
        manager = new McpClientManager(new McpGatewayProperties(), WebClient.builder(), mapper);
        controller = new ToolController(manager, null);
        door = backend(doorCalls);
        plain = backend(plainCalls);
    }

    @AfterEach
    void stop() {
        manager.shutdown();
        door.stop(0);
        plain.stop(0);
    }

    @Test
    void aCallCarriesTheCrewsTokenToTheServerRegisteredForItAndNoOtherCredential() {
        ServerRegistration server = manager.registerServer("peers", url(door), "http", List.of(),
            new ServerCredential("Authorization", OTHER_SECRET));
        manager.setCrewToken(server.id(), true);
        connected(server);

        ToolCallResponse reply = call(Map.of(HEADER, CREW_TOKEN));

        assertFalse(reply.isError(), reply.content());
        List<Seen> calls = doorCalls.stream().filter(s -> "tools/call".equals(s.method())).toList();
        assertEquals(1, calls.size());
        assertEquals("Bearer " + CREW_TOKEN, calls.get(0).authorization());
    }

    @Test
    void aCallWithoutATokenToSuchAServerIsRefusedBeforeAnyUpstreamCall() {
        ServerRegistration server = manager.registerServer("peers", url(door), "http");
        manager.setCrewToken(server.id(), true);
        connected(server);
        doorCalls.clear();

        ToolCallResponse reply = call(Map.of());

        assertTrue(reply.isError());
        assertTrue(reply.content().contains("calling crew's identity"), reply.content());
        assertTrue(doorCalls.isEmpty(), "an upstream call was made: " + doorCalls);
    }

    @Test
    void aTokenThatIsNotOneWordIsTreatedAsNone() {
        ServerRegistration server = manager.registerServer("peers", url(door), "http");
        manager.setCrewToken(server.id(), true);
        connected(server);
        doorCalls.clear();

        assertTrue(call(Map.of(HEADER, "two words")).isError());
        assertTrue(doorCalls.isEmpty());
    }

    @Test
    void aServerNotRegisteredForItNeverSeesTheToken() {
        ServerRegistration server = manager.registerServer("plain", url(plain), "http");
        connected(server);

        ToolCallResponse reply = call(Map.of(HEADER, CREW_TOKEN));

        assertFalse(reply.isError(), reply.content());
        assertTrue(plainCalls.stream().allMatch(s -> s.authorization() == null), plainCalls.toString());
    }

    @Test
    void reRegisteringWithoutTheFlagStopsCarryingTheToken() {
        ServerRegistration server = manager.registerServer("peers", url(door), "http");
        manager.setCrewToken(server.id(), true);
        manager.setCrewToken(server.id(), false);
        connected(server);
        doorCalls.clear();

        assertFalse(call(Map.of(HEADER, CREW_TOKEN)).isError());
        assertTrue(doorCalls.stream().allMatch(s -> s.authorization() == null), doorCalls.toString());
    }

    private ToolCallResponse call(Map<String, String> headers) {
        HttpHeaders http = new HttpHeaders();
        headers.forEach(http::add);
        ToolCallResponse reply = controller.callTool("ping", new ToolCallRequest(Map.of()), http, TestCallers.everyTool())
            .block(Duration.ofSeconds(30));
        assertNotNull(reply);
        return reply;
    }

    private void connected(ServerRegistration server) {
        awaitTrue(() -> manager.getServer(server.id()).status() == ServerStatus.CONNECTED
            && !manager.getToolsForServer(server.id()).isEmpty());
    }

    private static String url(HttpServer server) {
        return "http://127.0.0.1:" + server.getAddress().getPort();
    }

    private HttpServer backend(List<Seen> into) throws IOException {
        HttpServer server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        server.createContext("/", exchange -> receive(exchange, into));
        server.setExecutor(Executors.newCachedThreadPool());
        server.start();
        return server;
    }

    private void receive(HttpExchange exchange, List<Seen> into) throws IOException {
        if (FakeMcp.answeredNonPost(exchange)) {
            return;
        }
        JsonNode request = mapper.readTree(exchange.getRequestBody());
        String method = request.path("method").asText();
        into.add(new Seen(method, exchange.getRequestHeaders().getFirst("Authorization")));
        JsonNode id = request.get("id");
        if (id == null || id.isNull()) {
            exchange.sendResponseHeaders(202, -1);
            exchange.close();
            return;
        }
        String json = mapper.writeValueAsString(Map.of("jsonrpc", "2.0", "id", id, "result", resultFor(method)));
        byte[] body = ("event: message\ndata: " + json + "\n\n").getBytes(StandardCharsets.UTF_8);
        exchange.getResponseHeaders().add("Content-Type", "text/event-stream");
        exchange.getResponseHeaders().add("Mcp-Session-Id", "s-1");
        exchange.sendResponseHeaders(200, body.length);
        try (OutputStream out = exchange.getResponseBody()) {
            out.write(body);
        }
    }

    private static Object resultFor(String method) {
        return switch (method) {
            case "initialize" -> Map.of("protocolVersion", "2024-11-05",
                "capabilities", Map.of("tools", Map.of()),
                "serverInfo", Map.of("name", "fake", "version", "1"));
            case "tools/list" -> Map.of("tools", List.of(
                Map.of("name", "ping", "description", "ping", "inputSchema", Map.of("type", "object"))));
            default -> Map.of("content", List.of(Map.of("type", "text", "text", "ok")));
        };
    }

    private static void awaitTrue(BooleanSupplier condition) {
        Boolean met = Mono.fromSupplier(condition::getAsBoolean)
            .filter(Boolean::booleanValue)
            .repeatWhenEmpty(300, attempts -> attempts.delayElements(Duration.ofMillis(50)))
            .block(Duration.ofSeconds(20));
        assertTrue(Boolean.TRUE.equals(met), "timed out waiting for the server to connect");
    }
}
