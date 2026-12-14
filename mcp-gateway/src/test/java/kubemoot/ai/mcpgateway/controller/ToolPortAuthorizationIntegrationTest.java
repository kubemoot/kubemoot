package kubemoot.ai.mcpgateway.controller;

import com.fasterxml.jackson.databind.ObjectMapper;
import org.junit.jupiter.api.Test;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.boot.test.context.SpringBootTest;

import java.net.URI;
import java.net.http.HttpClient;
import java.net.http.HttpRequest;
import java.net.http.HttpResponse;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;

/** The wired gateway: the tool port's call route refuses a call with no token or before the operator's registry arrived. */
@SpringBootTest(webEnvironment = SpringBootTest.WebEnvironment.RANDOM_PORT)
class ToolPortAuthorizationIntegrationTest {

    private static final String CALL = "/tools/search/call";
    private static final String BODY = "{\"arguments\":{}}";

    @Value("${local.server.port}")
    private int toolPort;

    private HttpResponse<String> post(String path, String authorization) throws Exception {
        return post(path, authorization, BODY);
    }

    private HttpResponse<String> post(String path, String authorization, String body) throws Exception {
        HttpRequest.Builder builder = HttpRequest.newBuilder(URI.create("http://127.0.0.1:" + toolPort + path))
            .header("Content-Type", "application/json").POST(HttpRequest.BodyPublishers.ofString(body));
        if (authorization != null) {
            builder.header("Authorization", authorization);
        }
        return HttpClient.newHttpClient().send(builder.build(), HttpResponse.BodyHandlers.ofString());
    }

    @Test
    void aCallWithNoTokenIs401WithAPlainJsonError() throws Exception {
        var reply = post(CALL, null);
        assertEquals(401, reply.statusCode());
        var json = new ObjectMapper().readTree(reply.body());
        assertTrue(json.get("isError").asBoolean());
        assertTrue(json.get("content").asText().startsWith("refused: "), reply.body());
    }

    @Test
    void aCallBeforeTheRegistryArrivedIs503() throws Exception {
        var reply = post(CALL, "Bearer some-token");
        assertEquals(503, reply.statusCode());
        assertTrue(reply.body().contains("no caller registry yet"), reply.body());
    }

    @Test
    void theRegistryRouteIsNotServedOnTheToolPort() throws Exception {
        HttpRequest put = HttpRequest.newBuilder(URI.create("http://127.0.0.1:" + toolPort + "/admin/callers"))
            .header("Content-Type", "application/json").PUT(HttpRequest.BodyPublishers.ofString("{\"callers\":[]}")).build();
        assertEquals(404, HttpClient.newHttpClient().send(put, HttpResponse.BodyHandlers.discarding()).statusCode());
    }

    @Test
    void theMcpEndpointAndTheListingsRefuseACallerWithNoToken() throws Exception {
        var mcp = post("/mcp/messages", null, "{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"tools/call\",\"params\":{\"name\":\"search\"}}");
        assertEquals(200, mcp.statusCode());
        assertTrue(mcp.body().contains("-32001") && mcp.body().contains("refused: "), mcp.body());

        HttpRequest get = HttpRequest.newBuilder(URI.create("http://127.0.0.1:" + toolPort + "/tools")).GET().build();
        assertEquals(401, HttpClient.newHttpClient().send(get, HttpResponse.BodyHandlers.discarding()).statusCode());
        assertEquals(401, post("/tools/for-caller", null, "{\"conversationId\":\"c\",\"principalId\":\"p\"}").statusCode());
    }
}
