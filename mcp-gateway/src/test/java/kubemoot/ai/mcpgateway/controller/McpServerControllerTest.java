package kubemoot.ai.mcpgateway.controller;

import io.modelcontextprotocol.client.McpSyncClient;
import io.modelcontextprotocol.spec.McpSchema;
import kubemoot.ai.mcpgateway.mcpserver.McpEndpointFixture;

import kubemoot.ai.mcpgateway.authz.FakeVerifierConfig;
import kubemoot.ai.mcpgateway.service.Caller;
import kubemoot.ai.mcpgateway.service.McpClientManager;
import kubemoot.ai.mcpgateway.service.ToolRouter;
import org.awaitility.Awaitility;
import org.junit.jupiter.api.AfterAll;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import org.mockito.ArgumentCaptor;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.boot.test.context.SpringBootTest;
import org.springframework.context.annotation.Import;
import org.springframework.test.context.DynamicPropertyRegistry;
import org.springframework.test.context.DynamicPropertySource;
import org.springframework.test.context.bean.override.mockito.MockitoSpyBean;

import java.io.IOException;
import java.net.URI;
import java.net.http.HttpClient;
import java.net.http.HttpRequest;
import java.net.http.HttpResponse;
import java.nio.file.Files;
import java.nio.file.Path;
import java.time.Duration;
import java.util.ArrayList;
import java.util.List;
import java.util.Map;
import java.util.function.BooleanSupplier;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.Mockito.clearInvocations;
import static org.mockito.Mockito.never;
import static org.mockito.Mockito.times;
import static org.mockito.Mockito.verify;

/**
 * The MCP endpoint as a client of the official MCP SDK sees it, over both transports: Streamable
 * HTTP, and SSE (whose first event names the message endpoint of the session). Who may reach it and
 * whose each session is (the caller header, the operator's admin token) are the gateway's, kept in
 * front of the SDK's transports.
 */
@SpringBootTest(webEnvironment = SpringBootTest.WebEnvironment.RANDOM_PORT)
@Import(FakeVerifierConfig.class)
class McpServerControllerTest {

    private static final String OPERATOR_TOKEN = "operator-secret";
    private static final String ONE = McpEndpointFixture.AGENT_ONE;
    private static final String TWO = McpEndpointFixture.AGENT_TWO;
    private static Path callers;
    private static McpEndpointFixture.Backend backend;

    @Value("${local.server.port}")
    private int port;

    @Autowired
    private McpClientManager manager;

    @MockitoSpyBean
    private ToolRouter router;

    private final List<McpSyncClient> opened = new ArrayList<>();

    static {
        try {
            callers = Files.createTempFile("callers", ".json");
            Files.writeString(callers, McpEndpointFixture.LIST);
            backend = new McpEndpointFixture.Backend();
        } catch (IOException e) {
            throw new IllegalStateException(e);
        }
    }

    @AfterAll
    static void stopBackend() throws IOException {
        backend.stop();
        Files.deleteIfExists(callers);
    }

    @DynamicPropertySource
    static void scoped(DynamicPropertyRegistry registry) {
        registry.add("mcp.gateway.callers.file", callers::toString);
        registry.add("mcp.gateway.admin.token", () -> OPERATOR_TOKEN);
    }

    @BeforeEach
    void register() {
        manager.registerServer("wx", backend.url(), "http");
        awaitTrue("the tools are on the endpoint", () -> {
            try (McpSyncClient probe = McpEndpointFixture.streamable(port, ONE)) {
                probe.initialize();
                return probe.listTools().tools().size() == 1;
            } catch (RuntimeException e) {
                return false;
            }
        });
        clearInvocations(router);
        backend.called.clear();
    }

    @AfterEach
    void close() {
        opened.forEach(McpSyncClient::close);
        opened.clear();
    }

    private McpSyncClient streamable(String subject) {
        McpSyncClient client = McpEndpointFixture.streamable(port, subject);
        opened.add(client);
        return client;
    }

    private McpSyncClient sse(String subject) {
        McpSyncClient client = McpEndpointFixture.sse(port, subject);
        opened.add(client);
        return client;
    }

    private HttpResponse<String> post(String path, String subject, String bearer, String session, String body)
            throws Exception {
        HttpRequest.Builder request = HttpRequest.newBuilder(URI.create("http://127.0.0.1:" + port + path))
            .header("Content-Type", "application/json").header("Accept", "application/json, text/event-stream")
            .timeout(Duration.ofSeconds(15)).POST(HttpRequest.BodyPublishers.ofString(body));
        String token = bearer != null ? bearer : subject;
        if (token != null) {
            request.header("Authorization", "Bearer " + token);
        }
        if (session != null) {
            request.header("Mcp-Session-Id", session);
        }
        return HttpClient.newHttpClient().send(request.build(), HttpResponse.BodyHandlers.ofString());
    }

    private static final String INITIALIZE = "{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"initialize\",\"params\":"
        + "{\"protocolVersion\":\"2025-06-18\",\"capabilities\":{},\"clientInfo\":{\"name\":\"t\",\"version\":\"1\"}}}";

    @Test
    void theFirstEventNamesTheMessageEndpointForThatSession() throws Exception {
        HttpRequest request = HttpRequest.newBuilder(URI.create("http://127.0.0.1:" + port + "/mcp"))
            .header("Accept", "text/event-stream").header("Authorization", "Bearer " + ONE).GET().build();
        HttpResponse<java.io.InputStream> stream = HttpClient.newHttpClient()
            .send(request, HttpResponse.BodyHandlers.ofInputStream());
        try (var reader = new java.io.BufferedReader(new java.io.InputStreamReader(stream.body()))) {
            assertEquals(200, stream.statusCode());
            assertEquals("event:endpoint", reader.readLine().replace(" ", ""));
            String data = reader.readLine();
            assertTrue(data.replace("data:", "").trim().startsWith("/mcp/messages?sessionId="), data);
        }
    }

    @Test
    void aReplyIsAlsoSentOnTheOpenSession() {
        McpSyncClient client = sse(ONE);
        client.initialize();

        List<McpSchema.Tool> tools = client.listTools().tools();

        assertEquals(List.of("forecast"), tools.stream().map(McpSchema.Tool::name).sorted().toList(),
            "the reply to the message came back on the session's stream");
    }

    @Test
    void aReplyWithoutASessionOrForAnotherSessionIsReturnedAndNotStreamedToAnOpenOne() throws Exception {
        McpSyncClient open = sse(ONE);
        open.initialize();

        assertEquals(400, post("/mcp/messages", ONE, null, null, INITIALIZE).statusCode());
        assertEquals(404, post("/mcp/messages?sessionId=no-such-session", ONE, null, null, INITIALIZE).statusCode());

        assertEquals(1, open.listTools().tools().size(), "the open session is unharmed");
    }

    @Test
    void theCallersTokenNamesTheScope() {
        McpSyncClient client = streamable(ONE);
        client.initialize();
        client.callTool(new McpSchema.CallToolRequest("forecast", Map.of()));

        var caller = ArgumentCaptor.forClass(Caller.class);
        verify(router).callTool(any(), caller.capture());
        assertEquals(ONE, caller.getValue().subject());
        assertTrue(caller.getValue().scope().allows("wx", "forecast"));
        assertFalse(caller.getValue().scope().allows("wx", "radar"));
        assertEquals(List.of("forecast"), backend.called);
    }

    @Test
    void aCrewsTokenOnTheMcpPathReachesTheRouterOverBothTransports() {
        for (McpSyncClient client : List.of(McpEndpointFixture.streamable(port, ONE, "crew.token.a"),
                McpEndpointFixture.sse(port, ONE, "crew.token.b"))) {
            opened.add(client);
            client.initialize();
            client.callTool(new McpSchema.CallToolRequest("forecast", Map.of()));
        }

        var token = ArgumentCaptor.forClass(kubemoot.ai.mcpgateway.model.CallerToken.class);
        verify(router, times(2)).callTool(any(), any(), token.capture());
        assertEquals(List.of("crew.token.a", "crew.token.b"),
            token.getAllValues().stream().map(kubemoot.ai.mcpgateway.model.CallerToken::value).toList());
    }

    @Test
    void aCallWithNoCrewTokenReachesTheRouterAsItAlwaysDid() {
        McpSyncClient client = streamable(ONE);
        client.initialize();
        client.callTool(new McpSchema.CallToolRequest("forecast", Map.of()));

        verify(router).callTool(any(), any());
        verify(router, never()).callTool(any(), any(), any());
    }

    @Test
    void aMessageWithNoTokenIsRefused() throws Exception {
        assertEquals(401, post("/mcp", null, null, null, INITIALIZE).statusCode());
        assertEquals(401, post("/mcp/messages?sessionId=x", null, null, null, INITIALIZE).statusCode());
        HttpRequest open = HttpRequest.newBuilder(URI.create("http://127.0.0.1:" + port + "/mcp"))
            .header("Accept", "text/event-stream").GET().build();
        assertEquals(401, HttpClient.newHttpClient().send(open, HttpResponse.BodyHandlers.discarding()).statusCode());
        assertThrows(RuntimeException.class, () -> streamable(null).initialize());
        verify(router, never()).callTool(any(), any());
    }

    @Test
    void theOperatorsAdminTokenIsAdmitted() throws Exception {
        assertEquals(200, post("/mcp", null, OPERATOR_TOKEN, null, INITIALIZE).statusCode());
        assertEquals(401, post("/mcp", null, "another", null, INITIALIZE).statusCode());
        assertEquals(403, post("/mcp", "system:serviceaccount:crew-a:stranger", null, null, INITIALIZE).statusCode());
    }

    @Test
    void aSessionIsBoundToTheCallerThatOpenedIt() throws Exception {
        HttpResponse<String> opener = post("/mcp", ONE, null, null, INITIALIZE);
        assertEquals(200, opener.statusCode());
        String session = opener.headers().firstValue("Mcp-Session-Id").orElseThrow();
        String list = "{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"tools/list\"}";

        assertEquals(403, post("/mcp", TWO, null, session, list).statusCode(), "another caller is refused");
        assertEquals(200, post("/mcp", ONE, null, session, list).statusCode(), "the opener is served");
    }

    @Test
    void anSseSessionIsBoundToTheCallerThatOpenedIt() throws Exception {
        HttpRequest request = HttpRequest.newBuilder(URI.create("http://127.0.0.1:" + port + "/mcp"))
            .header("Accept", "text/event-stream").header("Authorization", "Bearer " + ONE).GET().build();
        HttpResponse<java.io.InputStream> stream = HttpClient.newHttpClient()
            .send(request, HttpResponse.BodyHandlers.ofInputStream());
        try (var reader = new java.io.BufferedReader(new java.io.InputStreamReader(stream.body()))) {
            reader.readLine();
            String endpoint = reader.readLine().replace("data:", "").trim();
            String list = "{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"tools/list\"}";

            assertEquals(403, post(endpoint, TWO, null, null, INITIALIZE).statusCode(), "another caller is refused");
            assertEquals(200, post(endpoint, ONE, null, null, INITIALIZE).statusCode(), "the opener is served");
            assertEquals(403, post(endpoint, TWO, null, null, list).statusCode(), "still refused once initialized");
        }
    }

    @Test
    void aJunkSessionHeaderDoesNotHideAnSseSessionAnotherCallerOpened() throws Exception {
        HttpRequest request = HttpRequest.newBuilder(URI.create("http://127.0.0.1:" + port + "/mcp"))
            .header("Accept", "text/event-stream").header("Authorization", "Bearer " + ONE).GET().build();
        HttpResponse<java.io.InputStream> stream = HttpClient.newHttpClient()
            .send(request, HttpResponse.BodyHandlers.ofInputStream());
        try (var reader = new java.io.BufferedReader(new java.io.InputStreamReader(stream.body()))) {
            reader.readLine();
            String endpoint = reader.readLine().replace("data:", "").trim();

            assertEquals(403, post(endpoint, TWO, null, "junk-session", INITIALIZE).statusCode(),
                "the session named in the query is checked whatever the header says");
            assertEquals(200, post(endpoint, ONE, null, "junk-session", INITIALIZE).statusCode(), "the opener is served");
        }
    }

    @Test
    void aToolCallOverStreamableHttpAndOverSseReachesTheBackend() {
        McpSyncClient viaHttp = streamable(ONE);
        viaHttp.initialize();
        McpSyncClient viaSse = sse(ONE);
        viaSse.initialize();

        var overHttp = viaHttp.callTool(new McpSchema.CallToolRequest("forecast", Map.of()));
        var overSse = viaSse.callTool(new McpSchema.CallToolRequest("forecast", Map.of()));

        assertEquals("wx:forecast", ((McpSchema.TextContent) overHttp.content().get(0)).text());
        assertEquals("wx:forecast", ((McpSchema.TextContent) overSse.content().get(0)).text());
    }

    @Test
    void aToolOutsideTheCallersListIsRefusedOverBothTransportsAndReachesNoServer() {
        for (McpSyncClient client : List.of(streamable(ONE), sse(ONE))) {
            client.initialize();

            var reply = client.callTool(new McpSchema.CallToolRequest("radar", Map.of()));

            assertTrue(reply.isError());
            assertTrue(((McpSchema.TextContent) reply.content().get(0)).text().contains("not in the tool list"));
        }
        assertTrue(backend.called.isEmpty());
    }

    private static void awaitTrue(String what, BooleanSupplier condition) {
        Awaitility.await(what).atMost(Duration.ofSeconds(20)).pollInterval(Duration.ofMillis(100))
                .until(condition::getAsBoolean);
    }

    @Test
    void aToolListHoldsOnlyTheCallersToolsOverEitherTransport() {
        for (McpSyncClient client : List.of(McpEndpointFixture.streamable(port, ONE), McpEndpointFixture.sse(port, ONE))) {
            opened.add(client);
            client.initialize();
            assertEquals(List.of("forecast"), client.listTools().tools().stream().map(McpSchema.Tool::name).toList());
        }
        for (McpSyncClient client : List.of(McpEndpointFixture.streamable(port, OPERATOR_TOKEN),
                McpEndpointFixture.sse(port, OPERATOR_TOKEN))) {
            opened.add(client);
            client.initialize();
            assertEquals(2, client.listTools().tools().size(), "the backend offers two, so the scope removed one");
        }
    }
}
