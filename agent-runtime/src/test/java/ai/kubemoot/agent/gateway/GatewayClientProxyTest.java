package ai.kubemoot.agent.gateway;

import ai.kubemoot.agent.config.AgentProperties;
import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import com.sun.net.httpserver.HttpExchange;
import com.sun.net.httpserver.HttpServer;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;

import java.io.IOException;
import java.net.InetSocketAddress;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.List;
import java.util.Map;
import java.util.Optional;
import java.util.concurrent.CopyOnWriteArrayList;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.when;

/**
 * The agent's tools through the tool gateway's proxy: a fake proxy that speaks MCP over streamable HTTP and
 * checks the token, to show the agent lists and calls through it with the token as the file holds it for
 * each request, that a refused call is a tool error and not an exception, and that without a token file
 * the client keeps calling the gateway's REST routes.
 */
class GatewayClientProxyTest {

    private static final ObjectMapper MAPPER = new ObjectMapper();
    private static final String ALLOWED = "token-allowed";

    private HttpServer server;
    private final List<String> authorizations = new CopyOnWriteArrayList<>();
    private final List<String> calledNames = new CopyOnWriteArrayList<>();
    private final List<String> restPaths = new CopyOnWriteArrayList<>();
    private final List<String> crewTokens = new CopyOnWriteArrayList<>();
    @TempDir
    Path dir;

    @BeforeEach
    void start() throws IOException {
        server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        server.createContext("/mcp", this::mcp);
        server.createContext("/admin", exchange -> {
            restPaths.add(exchange.getRequestMethod() + " " + exchange.getRequestURI().getPath());
            reply(exchange, 200, "{\"count\":1,\"tools\":[{\"name\":\"echo\",\"serverName\":\"everything\"}]}");
        });
        server.start();
    }

    @AfterEach
    void stop() {
        server.stop(0);
    }

    private void mcp(HttpExchange exchange) throws IOException {
        String body = new String(exchange.getRequestBody().readAllBytes(), StandardCharsets.UTF_8);
        String auth = exchange.getRequestHeaders().getFirst("Authorization");
        authorizations.add(String.valueOf(auth));
        crewTokens.add(String.valueOf(exchange.getRequestHeaders().getFirst(GatewayClient.CREW_TOKEN_HEADER)));
        if (!("Bearer " + ALLOWED).equals(auth)) {
            reply(exchange, 401, "{\"error\":\"unauthorized\"}");
            return;
        }
        if ("DELETE".equals(exchange.getRequestMethod()) || "GET".equals(exchange.getRequestMethod())) {
            exchange.sendResponseHeaders(405, -1);
            exchange.close();
            return;
        }
        JsonNode rpc = MAPPER.readTree(body);
        String method = rpc.path("method").asText();
        if (!rpc.has("id")) {
            exchange.sendResponseHeaders(202, -1);
            exchange.close();
            return;
        }
        reply(exchange, 200, "{\"jsonrpc\":\"2.0\",\"id\":" + rpc.get("id") + ",\"result\":" + result(method, rpc) + "}");
    }

    private String result(String method, JsonNode rpc) {
        return switch (method) {
            case "initialize" -> "{\"protocolVersion\":\"2025-03-26\",\"capabilities\":{\"tools\":{}},"
                    + "\"serverInfo\":{\"name\":\"fake\",\"version\":\"1\"}}";
            case "tools/list" -> "{\"tools\":["
                    + "{\"name\":\"a__echo\",\"description\":\"d\",\"inputSchema\":{\"type\":\"object\"},"
                    + "\"_meta\":{\"kubemoot.ai/server\":\"a\",\"kubemoot.ai/tool\":\"echo\"}},"
                    + "{\"name\":\"ping\",\"inputSchema\":{\"type\":\"object\"},"
                    + "\"_meta\":{\"kubemoot.ai/server\":\"b\",\"kubemoot.ai/tool\":\"ping\",\"kubemoot.ai/perPerson\":true}}]}";
            default -> callResult(rpc.path("params").path("name").asText());
        };
    }

    private String callResult(String name) {
        calledNames.add(name);
        return "forbidden".equals(name)
                ? "{\"content\":[{\"type\":\"text\",\"text\":\"tool failed\"}],\"isError\":true}"
                : "{\"content\":[{\"type\":\"text\",\"text\":\"ok " + name + "\"}]}";
    }

    private static void reply(HttpExchange exchange, int status, String json) throws IOException {
        byte[] out = json.getBytes(StandardCharsets.UTF_8);
        exchange.getResponseHeaders().set("Content-Type", "application/json");
        exchange.sendResponseHeaders(status, out.length);
        exchange.getResponseBody().write(out);
        exchange.close();
    }

    private GatewayClient client(Path tokenFile) {
        return client(tokenFile, null);
    }

    private GatewayClient client(Path tokenFile, Path crewTokenFile) {
        return client(tokenFile, crewTokenFile, tokenFile != null);
    }

    private GatewayClient client(Path tokenFile, Path crewTokenFile, boolean viaProxy) {
        var props = mock(AgentProperties.class);
        var gateway = mock(AgentProperties.Gateway.class);
        when(props.gateway()).thenReturn(gateway);
        when(gateway.endpoint()).thenReturn(Optional.of("http://127.0.0.1:" + server.getAddress().getPort()));
        when(gateway.viaProxy()).thenReturn(viaProxy);
        when(gateway.tokenFile()).thenReturn(Optional.ofNullable(tokenFile).map(Path::toString));
        when(gateway.peerTokenFile()).thenReturn(Optional.ofNullable(crewTokenFile).map(Path::toString));
        return new GatewayClient(props, MAPPER, new ai.kubemoot.agent.mcp.ProxyToolsFactory());
    }

    private Path token(String value) throws IOException {
        Path file = dir.resolve("token");
        Files.writeString(file, value + "\n");
        return file;
    }

    @Test
    void withATokenFileTheToolsAreListedThroughTheProxyWithTheirServers() throws IOException {
        var client = client(token(ALLOWED));
        assertTrue(client.viaProxy());

        var tools = client.listTools();

        assertEquals(2, tools.size());
        assertEquals("echo", tools.get(0).name());
        assertEquals("a", tools.get(0).server());
        assertFalse(tools.get(0).perPerson());
        assertEquals("ping", tools.get(1).name());
        assertEquals("b", tools.get(1).server());
        assertTrue(tools.get(1).perPerson());
        assertTrue(restPaths.isEmpty(), "no REST route is called in proxy mode: " + restPaths);
        assertTrue(client.lastListError().isEmpty());
    }

    @Test
    void aCallGoesUnderTheNameTheProxyListsAndCarriesTheToken() throws IOException {
        var client = client(token(ALLOWED));
        client.listTools();

        var result = client.callTool("a", "echo", Map.of("x", "1"), Map.of());

        assertTrue(result.success());
        assertEquals("ok a__echo", result.result());
        assertEquals(List.of("a__echo"), calledNames);
        assertTrue(authorizations.stream().allMatch(("Bearer " + ALLOWED)::equals), authorizations.toString());
    }

    @Test
    void theTokenIsReadFromItsFileForEachRequestSoARenewedTokenIsUsed() throws IOException {
        Path file = token("token-stale");
        var client = client(file);
        assertTrue(client.listTools().isEmpty() || client.lastListError().isPresent(), "a stale token lists nothing");

        Files.writeString(file, ALLOWED);
        var tools = client.listTools();

        assertEquals(2, tools.size(), "the renewed token is used without a restart");
        assertTrue(authorizations.contains("Bearer token-stale"));
        assertTrue(authorizations.contains("Bearer " + ALLOWED));
    }

    @Test
    void aCallTheProxyRefusesIsAToolErrorTheAgentCanReport() throws IOException {
        var client = client(token("garbage"));

        var result = client.callTool("a", "echo", Map.of(), Map.of());

        assertFalse(result.success());
        assertTrue(result.error().contains("echo"), result.error());
        assertTrue(calledNames.isEmpty());
    }

    @Test
    void aToolErrorFromTheGatewayIsKeptAsTheToolsOwnError() throws IOException {
        var result = client(token(ALLOWED)).callTool("a", "forbidden", Map.of(), Map.of());

        assertFalse(result.success());
        assertEquals("tool failed", result.error());
    }

    @Test
    void anUnreadableTokenFileIsAToolErrorAndNoRequestIsSent() {
        var result = client(dir.resolve("absent")).callTool("a", "echo", Map.of(), Map.of());

        assertFalse(result.success());
        assertTrue(authorizations.isEmpty(), "no request leaves without a token");
    }

    @Test
    void withoutATokenFileTheClientCallsTheGatewaysRestRoutes() {
        var client = client(null);

        assertFalse(client.viaProxy());
        var tools = client.listTools();

        assertEquals(1, tools.size());
        assertEquals(List.of("GET /admin/tools"), restPaths);
        assertTrue(authorizations.isEmpty());
    }

    @Test
    void aPersonsToolListCarriesTheTokenToo() throws IOException {
        var seen = new CopyOnWriteArrayList<String>();
        server.createContext("/tools", exchange -> {
            seen.add(String.valueOf(exchange.getRequestHeaders().getFirst("Authorization")));
            reply(exchange, 200, "{\"count\":0,\"tools\":[]}");
        });

        client(token(ALLOWED)).listToolsFor("conv-1", "principal-1");

        assertEquals(List.of("Bearer " + ALLOWED), seen);
    }

    @Test
    void theCrewsTokenIsPresentedOnEachProxyRequestWhenTheAgentHasOne() throws IOException {
        Path crew = dir.resolve("peer-token");
        Files.writeString(crew, "crew-token-1\n");
        var client = client(token(ALLOWED), crew);
        client.listTools();
        Files.writeString(crew, "crew-token-2");

        assertTrue(client.callTool("a", "echo", Map.of(), Map.of()).success());

        assertTrue(crewTokens.contains("crew-token-1"), crewTokens.toString());
        assertEquals("crew-token-2", crewTokens.get(crewTokens.size() - 1), "the renewed token is read for each request");
    }

    @Test
    void noCrewTokenHeaderIsSentWhenTheAgentHasNone() throws IOException {
        var client = client(token(ALLOWED));
        client.listTools();
        client.callTool("a", "echo", Map.of(), Map.of());

        assertTrue(crewTokens.stream().allMatch("null"::equals), crewTokens.toString());
    }

    @Test
    void anUnreadableCrewTokenFileSendsNoHeaderAndTheCallStillGoes() throws IOException {
        var client = client(token(ALLOWED), dir.resolve("absent"));

        assertTrue(client.callTool("a", "echo", Map.of(), Map.of()).success());
        assertTrue(crewTokens.stream().allMatch("null"::equals), crewTokens.toString());
    }

    @Test
    void theDirectRouteCarriesTheCrewsTokenToo() throws IOException {
        var seen = new CopyOnWriteArrayList<String>();
        server.createContext("/tools/echo/call", exchange -> {
            seen.add(String.valueOf(exchange.getRequestHeaders().getFirst(GatewayClient.CREW_TOKEN_HEADER)));
            reply(exchange, 200, "{\"isError\":false,\"content\":\"ok\"}");
        });
        Path crew = dir.resolve("peer-token");
        Files.writeString(crew, "crew-token-3\n");

        var result = client(null, crew).callTool("echo", Map.of(), Map.of());

        assertTrue(result.success());
        assertEquals(List.of("crew-token-3"), seen);
    }

    @Test
    void theRestRoutesCarryTheTokenAsTheFileHoldsItAndATokenDoesNotChooseTheProxy() throws IOException {
        var seen = new CopyOnWriteArrayList<String>();
        server.createContext("/tools/echo/call", exchange -> {
            seen.add(String.valueOf(exchange.getRequestHeaders().getFirst("Authorization")));
            reply(exchange, 200, "{\"isError\":false,\"content\":\"ok\"}");
        });
        server.createContext("/admin/tools", exchange -> {
            seen.add(String.valueOf(exchange.getRequestHeaders().getFirst("Authorization")));
            reply(exchange, 200, "{\"count\":1,\"tools\":[{\"name\":\"echo\",\"workspace\":true}]}");
        });
        Path file = token("first");
        var client = client(file, null, false);

        assertFalse(client.viaProxy());
        assertTrue(client.listTools().get(0).workspace());
        Files.writeString(file, "renewed");
        assertTrue(client.callTool("echo", Map.of(), Map.of()).success());

        assertEquals(List.of("Bearer first", "Bearer renewed"), seen);
        assertTrue(authorizations.isEmpty(), "the MCP endpoint is not used");
    }

    @Test
    void aRefusedRestRequestSaysWhatTheGatewayRefused() throws IOException {
        server.createContext("/tools/echo/call", exchange -> reply(exchange, 403, "{\"error\":\"refused: not yours\"}"));
        server.createContext("/admin/tools", exchange -> reply(exchange, 403, "{\"error\":\"refused: not a caller\"}"));
        var client = client(token("t"), null, false);

        assertTrue(client.listTools().isEmpty());
        assertTrue(client.lastListError().orElseThrow().contains("refused: not a caller"));
        assertTrue(client.callTool("echo", Map.of(), Map.of()).error().contains("refused: not yours"));
    }
}
