package kubemoot.ai.mcpgateway.service;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import com.sun.net.httpserver.HttpExchange;
import com.sun.net.httpserver.HttpServer;
import kubemoot.ai.mcpgateway.config.McpGatewayProperties;
import kubemoot.ai.mcpgateway.controller.ToolController;
import kubemoot.ai.mcpgateway.controller.ToolController.ToolListResponse;
import kubemoot.ai.mcpgateway.model.CallerCredentialConfig;
import kubemoot.ai.mcpgateway.model.CallerCredentialConfig.Mode;
import kubemoot.ai.mcpgateway.model.ServerCredential;
import kubemoot.ai.mcpgateway.model.ServerRegistration;
import kubemoot.ai.mcpgateway.model.ServerRegistration.ServerStatus;
import kubemoot.ai.mcpgateway.model.ToolInfo;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;
import org.springframework.http.HttpStatus;
import org.springframework.web.reactive.function.client.WebClient;
import org.springframework.web.server.ResponseStatusException;
import reactor.core.publisher.Mono;

import java.io.IOException;
import java.io.OutputStream;
import java.net.InetSocketAddress;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.time.Duration;
import java.time.Instant;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.TreeSet;
import java.util.concurrent.ConcurrentHashMap;
import java.util.concurrent.Executors;
import java.util.function.BooleanSupplier;
import java.util.stream.Collectors;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;

/**
 * What the gateway lists for one person across several servers: a server that carries the person's
 * credential lists what its own service offers that token, and every other server lists as it
 * always did. Through the controller, as the agent runtime reaches it.
 */
class ToolsForCallerTest {

    private static final String SA_TOKEN = "sa-token-projected-42";
    private static final String LISTING_SECRET = "LISTING-SECRET-7c1d";
    private static final String HTTP = "http";

    private final ObjectMapper mapper = new ObjectMapper().findAndRegisterModules();
    private final Map<String, Integer> leaseStatus = new ConcurrentHashMap<>();
    private final Map<String, String> leaseToken = new ConcurrentHashMap<>();
    private McpClientManager manager;
    private ToolController controller;
    private HttpServer expertServer;
    private HttpServer clusterServer;
    private HttpServer broker;

    @BeforeEach
    void start(@TempDir Path dir) throws IOException {
        Path tokenFile = dir.resolve("token");
        Files.writeString(tokenFile, SA_TOKEN + "\n");
        var properties = new McpGatewayProperties();
        properties.getCredentialBroker().setTokenFile(tokenFile.toString());
        expertServer = upstream(List.of("search", "ask_experts"), true);
        clusterServer = upstream(List.of("get_pods"), false);
        broker = broker();
        properties.getCredentialBroker().setUrl("http://127.0.0.1:" + broker.getAddress().getPort());
        manager = new McpClientManager(properties, WebClient.builder(), mapper);
        controller = new ToolController(manager, null);
        leaseStatus.put("conv-alice", 200);
        leaseToken.put("conv-alice", "ALICE-TOKEN");
        leaseStatus.put("conv-bob", 200);
        leaseToken.put("conv-bob", "BOB-TOKEN");
        ServerRegistration expert = manager.registerServer("oreilly", url(expertServer), HTTP, List.of(),
            new ServerCredential("Authorization", "Bearer " + LISTING_SECRET),
            new CallerCredentialConfig(Mode.REQUIRED, null, "oreilly", "O'Reilly", List.of(), false));
        ServerRegistration cluster = manager.registerServer("cluster", url(clusterServer), HTTP, List.of(), null);
        connected(expert);
        connected(cluster);
    }

    @AfterEach
    void stop() {
        manager.shutdown();
        expertServer.stop(0);
        clusterServer.stop(0);
        broker.stop(0);
    }

    @Test
    void eachPersonGetsTheirOwnServersToolsAndEveryoneGetsTheServersThatCarryNoCredential() {
        assertEquals(Set.of("search", "ask_experts", "get_pods"), names(forCaller("conv-alice", "alice")));
        assertEquals(Set.of("get_pods"), names(forCaller("conv-bob", "bob")),
            "the expert server refuses bob's token and has no fallback: none of its tools, never the shared list");
    }

    @Test
    void aPersonWithNoCredentialGetsNoToolsFromAServerThatNeedsOne() {
        leaseStatus.put("conv-alice", 404);

        assertEquals(Set.of("get_pods"), names(forCaller("conv-alice", "alice")));
    }

    @Test
    void theSharedListMarksTheToolsOfAServerThatListsPerPerson() {
        ToolListResponse shared = controller.listTools(TestCallers.everyTool());

        assertEquals(Set.of("search", "ask_experts"), shared.tools().stream()
            .filter(ToolInfo::perPerson).map(ToolInfo::name).collect(Collectors.toSet()));
        assertEquals(Set.of("get_pods"), shared.tools().stream()
            .filter(t -> !t.perPerson()).map(ToolInfo::name).collect(Collectors.toSet()));
    }

    @Test
    void aBodyWithoutBothIdsIsRefusedAndNotAnsweredWithTheSharedList() {
        for (Map<String, Object> body : List.of(Map.<String, Object>of(), Map.<String, Object>of("conversationId", "c"),
                Map.<String, Object>of("principalId", "p"), Map.<String, Object>of("conversationId", "bad id!",
                    "principalId", "p"))) {
            var error = assertThrows(ResponseStatusException.class,
                () -> controller.listToolsForCaller(body, TestCallers.everyTool()).block(Duration.ofSeconds(5)));
            assertEquals(HttpStatus.BAD_REQUEST, error.getStatusCode());
        }
    }

    // ---- helpers ------------------------------------------------------------------------------

    private ToolListResponse forCaller(String conversation, String principal) {
        ToolListResponse reply = controller.listToolsForCaller(
            Map.of("conversationId", conversation, "principalId", principal),
            TestCallers.everyTool()).block(Duration.ofSeconds(30));
        assertFalse(reply == null);
        return reply;
    }

    private static Set<String> names(ToolListResponse reply) {
        return new TreeSet<>(reply.tools().stream().map(ToolInfo::name).toList());
    }

    private static String url(HttpServer server) {
        return "http://127.0.0.1:" + server.getAddress().getPort() + "/mcp";
    }

    private void connected(ServerRegistration server) {
        awaitTrue(() -> manager.getServer(server.id()).status() == ServerStatus.CONNECTED
            && !manager.getToolsForServer(server.id()).isEmpty());
    }

    private HttpServer broker() throws IOException {
        HttpServer server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        server.createContext("/internal/v1/lease", exchange -> {
            JsonNode body = mapper.readTree(exchange.getRequestBody());
            String conversation = body.path("conversationId").asText();
            int status = leaseStatus.getOrDefault(conversation, 404);
            String json = status == 200 ? mapper.writeValueAsString(Map.of("token", leaseToken.get(conversation),
                "expiresAt", Instant.now().plusSeconds(600).toString())) : "{}";
            reply(exchange, status, json);
        });
        server.setExecutor(Executors.newCachedThreadPool());
        server.start();
        return server;
    }

    /** An upstream that lists its tools to the registration secret and to ALICE-TOKEN, and refuses BOB-TOKEN. */
    private HttpServer upstream(List<String> tools, boolean perPerson) throws IOException {
        HttpServer server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        server.createContext("/", exchange -> serve(exchange, tools, perPerson));
        server.setExecutor(Executors.newCachedThreadPool());
        server.start();
        return server;
    }

    private void serve(HttpExchange exchange, List<String> tools, boolean perPerson) throws IOException {
        String auth = String.valueOf(exchange.getRequestHeaders().getFirst("Authorization"));
        if ("DELETE".equals(exchange.getRequestMethod())) {
            reply(exchange, 200, "{}");
            return;
        }
        if (FakeMcp.answeredNonPost(exchange)) {
            return;
        }
        JsonNode request = mapper.readTree(exchange.getRequestBody());
        if (perPerson && auth.contains("BOB")) {
            reply(exchange, 403, "{\"message\":\"no\"}");
        } else if (request.get("id") == null || request.get("id").isNull()) {
            reply(exchange, 202, "");
        } else {
            exchange.getResponseHeaders().add("Mcp-Session-Id", "s-1");
            reply(exchange, 200, mapper.writeValueAsString(Map.of("jsonrpc", "2.0", "id", request.get("id"),
                "result", result(request.path("method").asText(), tools))));
        }
    }

    private static Object result(String method, List<String> tools) {
        if ("tools/list".equals(method)) {
            return Map.of("tools", tools.stream().map(name -> Map.of("name", name, "description", name,
                "inputSchema", Map.of("type", "object"))).toList());
        }
        return Map.of("protocolVersion", "2024-11-05", "capabilities", Map.of("tools", Map.of()),
            "serverInfo", Map.of("name", "fake", "version", "1"));
    }

    private static void reply(HttpExchange exchange, int status, String body) throws IOException {
        byte[] bytes = body.getBytes(StandardCharsets.UTF_8);
        exchange.getResponseHeaders().set("Content-Type", "application/json");
        if (bytes.length == 0) {
            exchange.sendResponseHeaders(status, -1);
            exchange.close();
            return;
        }
        exchange.sendResponseHeaders(status, bytes.length);
        try (OutputStream out = exchange.getResponseBody()) {
            out.write(bytes);
        }
    }

    private static void awaitTrue(BooleanSupplier condition) {
        Boolean met = Mono.fromSupplier(condition::getAsBoolean)
            .filter(Boolean::booleanValue)
            .repeatWhenEmpty(300, attempts -> attempts.delayElements(Duration.ofMillis(50)))
            .block(Duration.ofSeconds(20));
        assertTrue(Boolean.TRUE.equals(met), "timed out waiting for the server to connect");
    }
}
