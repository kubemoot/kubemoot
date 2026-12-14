package kubemoot.ai.mcpgateway.authz;

import com.fasterxml.jackson.databind.JsonNode;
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
import java.util.concurrent.atomic.AtomicReference;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;

/** The TokenReview request the gateway makes of the API server, and how it reads the answer. */
class KubernetesTokenReviewerTest {

    private static final String AUDIENCE = "kubemoot-mcp-gateway";
    private static final String OWN_TOKEN = "gateway-own-token";

    private final ObjectMapper mapper = new ObjectMapper();
    private HttpServer server;
    private final AtomicReference<String> body = new AtomicReference<>();
    private final AtomicReference<String> auth = new AtomicReference<>();
    private final AtomicReference<String> path = new AtomicReference<>();
    private volatile int status = 200;
    private volatile String answer = "{}";

    @TempDir
    Path dir;

    @BeforeEach
    void start() throws IOException {
        server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        server.createContext("/", exchange -> {
            body.set(new String(exchange.getRequestBody().readAllBytes(), StandardCharsets.UTF_8));
            auth.set(exchange.getRequestHeaders().getFirst("Authorization"));
            path.set(exchange.getRequestURI().getPath());
            byte[] out = answer.getBytes(StandardCharsets.UTF_8);
            exchange.sendResponseHeaders(status, out.length);
            exchange.getResponseBody().write(out);
            exchange.close();
        });
        server.start();
    }

    @AfterEach
    void stop() {
        server.stop(0);
    }

    private KubernetesTokenReviewer reviewer(Path tokenFile) {
        return new KubernetesTokenReviewer(mapper, "http://127.0.0.1:" + server.getAddress().getPort(), tokenFile, dir.resolve("ca.crt"));
    }

    private Path ownToken() throws IOException {
        return Files.writeString(dir.resolve("token"), OWN_TOKEN + "\n");
    }

    @Test
    void theRequestNamesTheCallersTokenAndTheAudienceAndCarriesTheGatewaysOwnToken() throws Exception {
        answer = "{\"status\":{\"authenticated\":true,\"user\":{\"username\":\"system:serviceaccount:ns:sa\"},\"audiences\":[\"" + AUDIENCE + "\"]}}";
        var review = reviewer(ownToken()).review("caller-token", AUDIENCE);

        assertTrue(review.authenticated());
        assertEquals("system:serviceaccount:ns:sa", review.userName());
        assertEquals(List.of(AUDIENCE), review.audiences());
        assertEquals("/apis/authentication.k8s.io/v1/tokenreviews", path.get());
        assertEquals("Bearer " + OWN_TOKEN, auth.get());
        JsonNode sent = mapper.readTree(body.get());
        assertEquals("TokenReview", sent.get("kind").asText());
        assertEquals("caller-token", sent.at("/spec/token").asText());
        assertEquals(AUDIENCE, sent.at("/spec/audiences/0").asText());
    }

    @Test
    void theGatewaysOwnTokenIsReadAgainOnEveryReview() throws Exception {
        Path file = ownToken();
        KubernetesTokenReviewer reviewer = reviewer(file);
        reviewer.review("t", AUDIENCE);
        Files.writeString(file, "rotated");
        reviewer.review("t", AUDIENCE);
        assertEquals("Bearer rotated", auth.get());
    }

    @Test
    void anAnswerThatDoesNotAuthenticateIsNotAuthenticated() throws Exception {
        answer = "{\"status\":{\"authenticated\":false,\"error\":\"invalid bearer token\"}}";
        var review = reviewer(ownToken()).review("t", AUDIENCE);
        assertFalse(review.authenticated());
        assertEquals("", review.userName());
        assertEquals(List.of(), review.audiences());
    }

    @Test
    void anApiServerErrorFailsClosedWith503AndNeverQuotesTheCallersToken() throws Exception {
        status = 500;
        Refusal refusal = assertThrows(Refusal.class, () -> reviewer(ownToken()).review("secret-caller-token", AUDIENCE));
        assertEquals(503, refusal.status());
        assertFalse(refusal.getMessage().contains("secret-caller-token"));
    }

    @Test
    void anUnreachableApiServerAndAMissingOwnTokenFailClosedWith503() throws Exception {
        Path token = ownToken();
        int port = server.getAddress().getPort();
        server.stop(0);
        var unreachable = new KubernetesTokenReviewer(mapper, "http://127.0.0.1:" + port + "/", token, dir.resolve("ca.crt"));
        assertEquals(503, assertThrows(Refusal.class, () -> unreachable.review("t", AUDIENCE)).status());
        var noToken = new KubernetesTokenReviewer(mapper, "http://127.0.0.1:" + port, dir.resolve("absent"), dir.resolve("ca.crt"));
        assertEquals(503, assertThrows(Refusal.class, () -> noToken.review("t", AUDIENCE)).status());
        server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        server.start();
    }

    @Test
    void anHttpsApiServerWithoutItsCaFileFailsClosedWith503() throws Exception {
        var tls = new KubernetesTokenReviewer(mapper, "https://127.0.0.1:1", ownToken(), dir.resolve("absent-ca.crt"));
        assertEquals(503, assertThrows(Refusal.class, () -> tls.review("t", AUDIENCE)).status());
    }
}
