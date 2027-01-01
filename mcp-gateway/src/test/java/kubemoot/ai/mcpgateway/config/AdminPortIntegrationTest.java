package kubemoot.ai.mcpgateway.config;

import kubemoot.ai.mcpgateway.authz.FakeVerifierConfig;
import org.junit.jupiter.api.Test;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.boot.test.context.SpringBootTest;
import org.springframework.context.annotation.Import;
import org.springframework.test.context.DynamicPropertyRegistry;
import org.springframework.test.context.DynamicPropertySource;

import java.io.IOException;
import java.net.ServerSocket;
import java.net.URI;
import java.net.http.HttpClient;
import java.net.http.HttpRequest;
import java.net.http.HttpResponse;
import java.util.List;

import static org.junit.jupiter.api.Assertions.assertEquals;

/** The gateway answers the tool port and the admin port with the split the filter enforces. */
@SpringBootTest(webEnvironment = SpringBootTest.WebEnvironment.RANDOM_PORT)
@Import(FakeVerifierConfig.class)
class AdminPortIntegrationTest {

    private static final String TOKEN = "integration-token";
    private static final int ADMIN_PORT = freePort();
    private static final String BODY = "{\"name\":\"x\",\"url\":\"http://127.0.0.1:1\",\"transport\":\"sse\"}";

    @Value("${local.server.port}")
    private int toolPort;

    @DynamicPropertySource
    static void admin(DynamicPropertyRegistry registry) {
        registry.add("mcp.gateway.admin.port", () -> ADMIN_PORT);
        registry.add("mcp.gateway.admin.token", () -> TOKEN);
    }

    private static int freePort() {
        try (ServerSocket socket = new ServerSocket(0)) {
            return socket.getLocalPort();
        } catch (IOException e) {
            throw new IllegalStateException(e);
        }
    }

    private int call(String method, int port, String path, String token, String body) throws Exception {
        HttpRequest.Builder builder = HttpRequest.newBuilder(URI.create("http://127.0.0.1:" + port + path));
        builder.method(method, body == null ? HttpRequest.BodyPublishers.noBody() : HttpRequest.BodyPublishers.ofString(body));
        if (body != null) {
            builder.header("Content-Type", "application/json");
        }
        if (token != null) {
            builder.header("Authorization", "Bearer " + token);
        }
        return HttpClient.newHttpClient().send(builder.build(), HttpResponse.BodyHandlers.discarding()).statusCode();
    }

    @Test
    void registrationWithoutTokenIs401() throws Exception {
        assertEquals(401, call("POST", ADMIN_PORT, "/admin/servers", null, BODY));
    }

    /** A registration body as the operator builds it: name, url and transport, then the optional fields given. */
    private static String registration(String name, String optionalFields) {
        return "{\"name\":\"" + name + "\",\"url\":\"http://127.0.0.1:1\",\"transport\":\"http\"" + optionalFields + "}";
    }

    private int register(String body) throws Exception {
        return call("POST", ADMIN_PORT, "/admin/servers", TOKEN, body);
    }

    @Test
    void registrationAsTheOperatorSendsItIs201() throws Exception {
        // The operator leaves out crewToken unless it is true, and the server's HTTP stack parses the body.
        assertEquals(201, register(registration("no-crew-token", "")));
        assertEquals(201, register(registration("relay", ",\"callerCredential\":{\"mode\":\"Off\",\"relayContext\":true}")));
        assertEquals(201, register(registration("crew-token", ",\"crewToken\":true")));
        assertEquals(201, register(registration("null-crew-token", ",\"crewToken\":null")));
    }

    @Test
    void registrationWithWrongTokenIs401() throws Exception {
        assertEquals(401, call("POST", ADMIN_PORT, "/admin/servers", "wrong", BODY));
    }

    @Test
    void adminPortWithRightTokenServesAdminRoutes() throws Exception {
        assertEquals(200, call("GET", ADMIN_PORT, "/admin/servers", TOKEN, null));
        assertEquals(200, call("GET", ADMIN_PORT, "/admin/feedback", TOKEN, null));
    }

    @Test
    void theCallersRevisionIsAnAdminRoute() throws Exception {
        String path = "/admin/callers/revision";
        assertEquals(200, call("GET", ADMIN_PORT, path, TOKEN, null));
        assertEquals(401, call("GET", ADMIN_PORT, path, null, null));
        assertEquals(401, call("GET", ADMIN_PORT, path, "wrong", null));
        assertEquals(404, call("GET", toolPort, path, TOKEN, null));
    }

    @Test
    void adminPortServesNothingElse() throws Exception {
        assertEquals(404, call("GET", ADMIN_PORT, "/actuator/health", TOKEN, null));
    }

    @Test
    void everyRouteOfTheToolPortNeedsAToken() throws Exception {
        for (String path : List.of("/admin/tools", "/admin/search/tools?query=x", "/admin/servers/x/tools", "/tools",
                "/mcp", "/mcp/messages")) {
            assertEquals(401, call("GET", toolPort, path, null, null), path);
        }
        assertEquals(401, call("POST", toolPort, "/tools/x/call", null, "{}"));
        assertEquals(401, call("POST", toolPort, "/tools/for-caller", null, "{}"));
        assertEquals(401, call("POST", toolPort, "/mcp", null, "{}"));
        assertEquals(401, call("POST", toolPort, "/mcp/messages?sessionId=x", null, "{}"));
        assertEquals(401, call("GET", toolPort, "/tools", "not-a-token", null));
    }

    @Test
    void theOperatorsAdminTokenReadsTheToolPort() throws Exception {
        assertEquals(200, call("GET", toolPort, "/admin/tools", TOKEN, null));
        assertEquals(200, call("GET", toolPort, "/tools", TOKEN, null));
    }

    @Test
    void anAccountThatIsNotACallerIsRefused() throws Exception {
        assertEquals(503, call("GET", toolPort, "/tools", "system:serviceaccount:crew-a:agent-one", null),
            "with no callers list the gateway admits no account");
    }

    @Test
    void theHealthProbeNeedsNoToken() throws Exception {
        assertEquals(200, call("GET", toolPort, "/actuator/health", null, null));
    }

    @Test
    void mutatingAdminRoutesAreNotServedOnToolPort() throws Exception {
        assertEquals(404, call("POST", toolPort, "/admin/servers", TOKEN, BODY));
        assertEquals(404, call("DELETE", toolPort, "/admin/servers/x", TOKEN, null));
        assertEquals(404, call("GET", toolPort, "/admin/servers", TOKEN, null));
        assertEquals(404, call("GET", toolPort, "/admin/feedback", TOKEN, null));
    }
}
