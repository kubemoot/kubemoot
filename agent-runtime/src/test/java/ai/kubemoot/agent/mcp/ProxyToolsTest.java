package ai.kubemoot.agent.mcp;

import ai.kubemoot.agent.mcp.McpClientService.ProxyTools;
import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import com.sun.net.httpserver.HttpExchange;
import com.sun.net.httpserver.HttpServer;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;

import java.io.IOException;
import java.net.InetSocketAddress;
import java.nio.charset.StandardCharsets;
import java.util.List;
import java.util.Map;
import java.util.concurrent.CopyOnWriteArrayList;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicInteger;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;

/**
 * The proxy's tool client on its own, against a fake MCP endpoint: the token is read again for each
 * request, a failed request drops the session so the next one starts a new one, and a refusal by the
 * proxy comes back as a tool error and keeps the session.
 */
class ProxyToolsTest {

    private static final ObjectMapper MAPPER = new ObjectMapper();
    private static final String TOKEN = "token-1";
    private static final String BLOCKED = "blocked";
    private static final String BROKEN = "broken";
    private static final String SLOW = "slow";

    private HttpServer server;
    private final ExecutorService handlers = Executors.newCachedThreadPool();
    private final List<String> authorizations = new CopyOnWriteArrayList<>();
    private final AtomicInteger initializes = new AtomicInteger();
    private volatile boolean failNextList;
    private final CountDownLatch slowArrived = new CountDownLatch(1);
    private final CountDownLatch slowMayAnswer = new CountDownLatch(1);

    @BeforeEach
    void start() throws IOException {
        server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        server.createContext("/mcp", this::mcp);
        server.setExecutor(handlers); // several requests are served at once
        server.start();
    }

    @AfterEach
    void stop() {
        slowMayAnswer.countDown();
        server.stop(0);
        handlers.shutdownNow();
    }

    private void mcp(HttpExchange exchange) throws IOException {
        String body = new String(exchange.getRequestBody().readAllBytes(), StandardCharsets.UTF_8);
        authorizations.add(String.valueOf(exchange.getRequestHeaders().getFirst("Authorization")));
        if ("GET".equals(exchange.getRequestMethod()) || "DELETE".equals(exchange.getRequestMethod())) {
            exchange.sendResponseHeaders(405, -1);
            exchange.close();
            return;
        }
        JsonNode rpc = MAPPER.readTree(body);
        if (!rpc.has("id")) {
            exchange.sendResponseHeaders(202, -1);
            exchange.close();
            return;
        }
        String method = rpc.path("method").asText();
        if ("tools/list".equals(method) && failNextList) {
            failNextList = false;
            reply(exchange, 500, "{\"error\":\"boom\"}");
            return;
        }
        String called = rpc.path("params").path("name").asText();
        if (BROKEN.equals(called)) {
            reply(exchange, 500, "{\"error\":\"boom\"}");
            return;
        }
        if (SLOW.equals(called)) {
            holdTheSlowCall();
        }
        reply(exchange, 200, "{\"jsonrpc\":\"2.0\",\"id\":" + rpc.get("id") + "," + answer(method, rpc) + "}");
    }

    private void holdTheSlowCall() throws IOException {
        slowArrived.countDown();
        try {
            if (!slowMayAnswer.await(20, TimeUnit.SECONDS)) {
                throw new IOException("the slow call was never released");
            }
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
            throw new IOException(e);
        }
    }

    private String answer(String method, JsonNode rpc) {
        return switch (method) {
            case "initialize" -> {
                initializes.incrementAndGet();
                yield "\"result\":{\"protocolVersion\":\"2025-03-26\",\"capabilities\":{\"tools\":{}},"
                        + "\"serverInfo\":{\"name\":\"fake\",\"version\":\"1\"}}";
            }
            case "tools/list" -> "\"result\":{\"tools\":[{\"name\":\"echo\",\"inputSchema\":{\"type\":\"object\"}}]}";
            default -> BLOCKED.equals(rpc.path("params").path("name").asText())
                    ? "\"error\":{\"code\":-32602,\"message\":\"unknown resource\"}"
                    : "\"result\":{\"content\":[{\"type\":\"text\",\"text\":\"ok\"}]}";
        };
    }

    private static void reply(HttpExchange exchange, int status, String json) throws IOException {
        byte[] out = json.getBytes(StandardCharsets.UTF_8);
        exchange.getResponseHeaders().set("Content-Type", "application/json");
        exchange.sendResponseHeaders(status, out.length);
        exchange.getResponseBody().write(out);
        exchange.close();
    }

    private ProxyTools tools(ai.kubemoot.agent.gateway.ToolProxy.TokenSource token) {
        return new ProxyTools("http://127.0.0.1:" + server.getAddress().getPort() + "/mcp", token, MAPPER);
    }

    @Test
    void theTokenIsReadAgainForEveryRequest() {
        var reads = new AtomicInteger();
        var tools = tools(() -> TOKEN + "-" + reads.incrementAndGet());

        tools.list();
        tools.call("", "echo", Map.of(), Map.of());

        assertTrue(reads.get() >= 3, "initialize, list and call each read the token: " + reads);
        assertTrue(authorizations.contains("Bearer " + TOKEN + "-1"));
        assertTrue(authorizations.contains("Bearer " + TOKEN + "-" + reads.get()));
    }

    @Test
    void aFailedRequestDropsTheSessionAndTheNextOneStartsANewSession() {
        var tools = tools(() -> TOKEN);
        tools.list();
        assertEquals(1, initializes.get());

        failNextList = true;
        assertThrows(RuntimeException.class, tools::list);
        var again = tools.list();

        assertEquals(1, again.size());
        assertEquals(2, initializes.get(), "the dropped session was not reused");
    }

    @Test
    void aCallThatFailsLeavesTheCallBesideItToFinishOnItsSession() throws Exception {
        var tools = tools(() -> TOKEN);
        tools.list();
        var slow = handlers.submit(() -> tools.call("", SLOW, Map.of(), Map.of()));
        assertTrue(slowArrived.await(20, TimeUnit.SECONDS), "the slow call never reached the server");

        var broken = tools.call("", BROKEN, Map.of(), Map.of());
        var next = tools.call("", "echo", Map.of(), Map.of());
        slowMayAnswer.countDown();

        assertFalse(broken.success());
        assertTrue(next.success(), next.error());
        var finished = slow.get(20, TimeUnit.SECONDS);
        assertTrue(finished.success(), "the sibling was cut off: " + finished.error());
        assertEquals(2, initializes.get(), "one failure, one new session");
    }

    @Test
    void anUnreadableTokenFailsTheCallAsAToolErrorAndDropsNothingToReuse() {
        var tools = tools(() -> {
            throw new IOException("gone");
        });

        var result = tools.call("", "echo", Map.of(), Map.of());

        assertFalse(result.success());
        assertTrue(result.error().contains("echo"), result.error());
        assertTrue(authorizations.isEmpty(), "no request leaves without a token");
    }

    @Test
    void aRefusalByTheProxyIsAToolErrorAndKeepsTheSession() {
        var tools = tools(() -> TOKEN);
        tools.list();

        var refused = tools.call("", BLOCKED, Map.of(), Map.of());
        var allowed = tools.call("", "echo", Map.of(), Map.of());

        assertFalse(refused.success());
        assertTrue(refused.error().contains("refused " + BLOCKED), refused.error());
        assertTrue(allowed.success());
        assertEquals(1, initializes.get(), "a refusal is the proxy's answer, not a broken session");
    }
}
