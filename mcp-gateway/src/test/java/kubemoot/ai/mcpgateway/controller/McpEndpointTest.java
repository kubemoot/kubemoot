package kubemoot.ai.mcpgateway.controller;

import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.boot.test.context.SpringBootTest;

import java.net.URI;
import java.net.http.HttpClient;
import java.net.http.HttpRequest;
import java.net.http.HttpResponse;
import java.time.Duration;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;

/**
 * What the gateway's MCP endpoint answers to each method, by the wire: the SDK serves the protocol, so
 * these are the answers a client of any language sees. The tests that checked the same of the gateway's
 * own router (ToolRouterTest, ToolRouterMetaTest) moved here when the router left the protocol to the SDK.
 */
@SpringBootTest(webEnvironment = SpringBootTest.WebEnvironment.RANDOM_PORT,
        properties = "mcp.gateway.admin.token=endpoint-test-token")
class McpEndpointTest {

    private static final String INITIALIZE = "{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"initialize\",\"params\":"
        + "{\"protocolVersion\":\"2025-06-18\",\"capabilities\":{},\"clientInfo\":{\"name\":\"t\",\"version\":\"1\"}}}";

    @Value("${local.server.port}")
    private int port;

    private String session;
    private String initializeBody;

    @BeforeEach
    void handshake() throws Exception {
        HttpResponse<String> reply = post(null, INITIALIZE);
        assertEquals(200, reply.statusCode());
        session = reply.headers().firstValue("Mcp-Session-Id").orElseThrow();
        initializeBody = reply.body();
        assertEquals(202, post(session, "{\"jsonrpc\":\"2.0\",\"method\":\"notifications/initialized\"}").statusCode());
    }

    private HttpResponse<String> post(String sessionId, String body) throws Exception {
        HttpRequest.Builder request = HttpRequest.newBuilder(URI.create("http://127.0.0.1:" + port + "/mcp"))
            .header("Authorization", "Bearer endpoint-test-token")
            .header("Content-Type", "application/json").header("Accept", "application/json, text/event-stream")
            .timeout(Duration.ofSeconds(15)).POST(HttpRequest.BodyPublishers.ofString(body));
        if (sessionId != null) {
            request.header("Mcp-Session-Id", sessionId);
        }
        return HttpClient.newHttpClient().send(request.build(), HttpResponse.BodyHandlers.ofString());
    }

    private String ask(String method, String params) throws Exception {
        return post(session, "{\"jsonrpc\":\"2.0\",\"id\":7,\"method\":\"" + method + "\",\"params\":" + params + "}").body();
    }

    @Test
    void aRequestWithoutAMethodIsInvalid() throws Exception {
        int status = post(session, "{\"jsonrpc\":\"2.0\",\"id\":3}").statusCode();
        assertTrue(status >= 400 && status < 500, "status " + status);
    }

    @Test
    void anUnknownMethodIsNotFound() throws Exception {
        assertTrue(ask("bogus", "{}").contains("-32601"));
    }

    @Test
    void initializeAdvertisesToolsResourcesAndPrompts() {
        assertTrue(initializeBody.contains("\"tools\""), initializeBody);
        assertTrue(initializeBody.contains("\"resources\""), initializeBody);
        assertTrue(initializeBody.contains("\"prompts\""), initializeBody);
    }

    @Test
    void initializedAndTheEmptyListsAnswerWithEmptyResults() throws Exception {
        String resources = ask("resources/list", "{}");
        String prompts = ask("prompts/list", "{}");
        assertTrue(resources.contains("\"resources\":[]"), resources);
        assertTrue(prompts.contains("\"prompts\":[]"), prompts);
    }

    @Test
    void readingResourcesAndGettingPromptsAreNotImplemented() throws Exception {
        assertTrue(ask("resources/read", "{\"uri\":\"file:///etc/passwd\"}").contains("\"error\""));
        assertTrue(ask("prompts/get", "{\"name\":\"x\"}").contains("\"error\""));
    }

    @Test
    void toolsCallWithoutAParamsNameIsInvalid() throws Exception {
        String answer = ask("tools/call", "{\"arguments\":{}}");
        assertTrue(answer.contains("\"error\"") || answer.isEmpty(), answer);
    }

    @Test
    void aNotificationIsAcknowledgedWithNoReply() throws Exception {
        for (String method : new String[] {"notifications/initialized", "notifications/cancelled"}) {
            HttpResponse<String> reply = post(session, "{\"jsonrpc\":\"2.0\",\"method\":\"" + method + "\"}");
            assertEquals(202, reply.statusCode(), method);
            assertEquals("", reply.body(), method);
        }
    }

    @Test
    void anUnknownRequestIsStillAnError() throws Exception {
        assertTrue(ask("no/such", "{}").contains("-32601"));
    }
}
