package ai.kubemoot.agent.gateway;

import ai.kubemoot.agent.config.AgentProperties;
import com.fasterxml.jackson.databind.ObjectMapper;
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

/** The runtime presents its gateway token on every tool call, re-reads it, and shows the agent why a call was refused. */
class GatewayClientTokenTest {

    private static final String CALL_PATH = "/tools/search/call";
    private static final String AUTHORIZATION = "Authorization";

    private HttpServer server;
    private final List<String> authorizations = new CopyOnWriteArrayList<>();
    private volatile int status = 200;
    private volatile String reply = "{\"isError\":false,\"content\":\"done\"}";

    @TempDir
    Path dir;

    @BeforeEach
    void start() throws IOException {
        server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        server.createContext(CALL_PATH, exchange -> {
            authorizations.add(String.valueOf(exchange.getRequestHeaders().getFirst(AUTHORIZATION)));
            byte[] bytes = reply.getBytes(StandardCharsets.UTF_8);
            exchange.sendResponseHeaders(status, bytes.length);
            exchange.getResponseBody().write(bytes);
            exchange.close();
        });
        server.start();
    }

    @AfterEach
    void stop() {
        server.stop(0);
    }

    private GatewayClient client(Optional<String> tokenFile) {
        var props = mock(AgentProperties.class);
        var gateway = mock(AgentProperties.Gateway.class);
        when(props.gateway()).thenReturn(gateway);
        when(gateway.endpoint()).thenReturn(Optional.of("http://127.0.0.1:" + server.getAddress().getPort()));
        when(gateway.tokenFile()).thenReturn(tokenFile);
        return new GatewayClient(props, new ObjectMapper());
    }

    private Optional<String> file(String content) throws IOException {
        return Optional.of(Files.writeString(dir.resolve("token"), content).toString());
    }

    @Test
    void everyCallCarriesTheTokenAsABearer() throws Exception {
        var client = client(file("projected-token\n"));
        assertTrue(client.callTool("search", Map.of()).success());
        client.callTool("srv", "search", Map.of("q", "x"), Map.of());
        assertEquals(List.of("Bearer projected-token", "Bearer projected-token"), authorizations);
    }

    @Test
    void aRenewedTokenIsPickedUpWithoutARestart() throws Exception {
        var path = file("first");
        var client = client(path);
        client.callTool("search", Map.of());
        Files.writeString(Path.of(path.get()), "second");
        client.callTool("search", Map.of());
        assertEquals(List.of("Bearer first", "Bearer second"), authorizations);
    }

    @Test
    void aRuntimeWithNoTokenFileSendsNoHeaderAndTheRefusalIsWhatTheAgentReads() {
        status = 401;
        reply = "{\"isError\":true,\"content\":\"refused: the call carries no ServiceAccount token (Authorization: Bearer)\"}";
        var result = client(Optional.empty()).callTool("search", Map.of());
        assertEquals(List.of("null"), authorizations);
        assertFalse(result.success());
        assertTrue(result.error().contains("401") && result.error().contains("refused: the call carries no ServiceAccount token"),
                result.error());
    }

    @Test
    void aToolOutsideTheListIsReportedWithTheGatewaysReason() throws Exception {
        status = 403;
        reply = "{\"isError\":true,\"content\":\"refused: tool search of server srv is not enabled for crew pilot\"}";
        var result = client(file("t")).callTool("search", Map.of());
        assertFalse(result.success());
        assertTrue(result.error().contains("403") && result.error().contains("not enabled for crew pilot"), result.error());
    }

    @Test
    void aTokenFileThatCannotBeReadFailsTheCallWithoutReachingTheGateway() {
        var result = client(Optional.of(dir.resolve("absent").toString())).callTool("search", Map.of());
        assertFalse(result.success());
        assertTrue(result.error().contains("gateway token file could not be read"), result.error());
        assertTrue(authorizations.isEmpty());
    }

    @Test
    void thePersonsToolListCarriesTheTokenToo() throws Exception {
        server.createContext("/tools/for-caller", exchange -> {
            authorizations.add(String.valueOf(exchange.getRequestHeaders().getFirst(AUTHORIZATION)));
            byte[] bytes = "{\"count\":0,\"tools\":[]}".getBytes(StandardCharsets.UTF_8);
            exchange.sendResponseHeaders(200, bytes.length);
            exchange.getResponseBody().write(bytes);
            exchange.close();
        });
        assertTrue(client(file("list-token")).listToolsFor("c", "p").isPresent());
        assertEquals(List.of("Bearer list-token"), authorizations);
    }
}
