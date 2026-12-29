package kubemoot.ai.mcpgateway.controller;

import kubemoot.ai.mcpgateway.authz.FakeVerifierConfig;
import org.junit.jupiter.api.Test;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.boot.test.context.SpringBootTest;
import org.springframework.context.annotation.Import;

import java.net.URI;
import java.net.http.HttpClient;
import java.net.http.HttpRequest;
import java.net.http.HttpResponse;
import java.time.Duration;
import java.util.List;

import static org.junit.jupiter.api.Assertions.assertEquals;

/** A header that names a caller identifies nobody: only the token does. */
@SpringBootTest(webEnvironment = SpringBootTest.WebEnvironment.RANDOM_PORT)
@Import(FakeVerifierConfig.class)
class McpServerControllerUnscopedTest {

    private static final String SUBJECT = "system:serviceaccount:crew-a:agent-one";

    @Value("${local.server.port}")
    private int port;

    @Test
    void theCallerHeaderNeverConfersIdentity() throws Exception {
        for (String path : List.of("/mcp", "/tools")) {
            HttpRequest request = HttpRequest.newBuilder(URI.create("http://127.0.0.1:" + port + path))
                    .header("x-kubemoot-caller", SUBJECT).header("Accept", "text/event-stream")
                    .timeout(Duration.ofSeconds(15)).GET().build();

            assertEquals(401, HttpClient.newHttpClient()
                    .send(request, HttpResponse.BodyHandlers.discarding()).statusCode(), path);
        }
    }
}
