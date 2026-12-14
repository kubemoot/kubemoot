package ai.kubemoot.agent.gateway;

import ai.kubemoot.agent.config.AgentProperties;
import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import com.sun.net.httpserver.HttpServer;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;

import java.io.IOException;
import java.net.InetSocketAddress;
import java.nio.charset.StandardCharsets;
import java.util.Optional;
import java.util.concurrent.atomic.AtomicReference;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.when;

/**
 * The wire between the runtime and the gateway for one person's tool list: what is sent (the two ids
 * and no credential), what is read (each tool's server and whether it is listed per person), and that
 * an answer the gateway did not give is never turned into a list.
 */
class GatewayClientPersonToolsTest {

    private static final ObjectMapper MAPPER = new ObjectMapper();
    private static final String LIST = """
            {"count":2,"tools":[
              {"name":"search","description":"s","inputSchema":{"type":"object"},"serverName":"oreilly","perPerson":true},
              {"name":"get_pods","description":"p","serverName":"cluster"}]}""";

    private HttpServer server;
    private final AtomicReference<String> path = new AtomicReference<>();
    private final AtomicReference<String> body = new AtomicReference<>();
    private final AtomicReference<String> authorization = new AtomicReference<>();
    private volatile int status = 200;

    @BeforeEach
    void start() throws IOException {
        server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        server.createContext("/", exchange -> {
            path.set(exchange.getRequestMethod() + " " + exchange.getRequestURI().getPath());
            body.set(new String(exchange.getRequestBody().readAllBytes(), StandardCharsets.UTF_8));
            authorization.set(exchange.getRequestHeaders().getFirst("Authorization"));
            byte[] out = LIST.getBytes(StandardCharsets.UTF_8);
            exchange.getResponseHeaders().set("Content-Type", "application/json");
            exchange.sendResponseHeaders(status, status == 200 ? out.length : -1);
            if (status == 200) {
                exchange.getResponseBody().write(out);
            }
            exchange.close();
        });
        server.start();
    }

    @AfterEach
    void stop() {
        server.stop(0);
    }

    private GatewayClient client() {
        var props = mock(AgentProperties.class);
        var gateway = mock(AgentProperties.Gateway.class);
        when(props.gateway()).thenReturn(gateway);
        when(gateway.endpoint()).thenReturn(Optional.of("http://127.0.0.1:" + server.getAddress().getPort()));
        return new GatewayClient(props, MAPPER, ai.kubemoot.agent.mcp.McpClientService.ProxyTools::new);
    }

    @Test
    void askingForAPersonsToolsSendsTheTwoIdsAndNothingElse() throws Exception {
        var tools = client().listToolsFor("conv-1", "principal-1").orElseThrow();

        assertEquals("POST /tools/for-caller", path.get());
        JsonNode sent = MAPPER.readTree(body.get());
        assertEquals(2, sent.size());
        assertEquals("conv-1", sent.path("conversationId").asText());
        assertEquals("principal-1", sent.path("principalId").asText());
        assertEquals(null, authorization.get(), "no credential rides on the ask");
        assertEquals(2, tools.size());
    }

    @Test
    void eachToolCarriesItsServerAndWhetherItIsListedPerPerson() {
        var tools = client().listToolsFor("conv-1", "principal-1").orElseThrow();

        assertEquals("oreilly", tools.get(0).server());
        assertTrue(tools.get(0).perPerson());
        assertEquals("cluster", tools.get(1).server());
        assertFalse(tools.get(1).perPerson(), "a gateway that does not say is not claiming a per-person tool");
    }

    @Test
    void theSharedListCarriesTheSameFlag() {
        var tools = client().listTools();

        assertEquals("GET /admin/tools", path.get());
        assertTrue(tools.get(0).perPerson());
        assertFalse(tools.get(1).perPerson());
    }

    @Test
    void anAnswerThatIsNotASuccessIsNoListAtAll() {
        for (int code : new int[] {400, 403, 404, 500, 503}) {
            status = code;
            assertTrue(client().listToolsFor("conv-1", "principal-1").isEmpty(), "HTTP " + code);
        }
    }

    @Test
    void aGatewayThatCannotBeReachedIsNoListAtAll() {
        server.stop(0);

        assertTrue(client().listToolsFor("conv-1", "principal-1").isEmpty());
    }
}
