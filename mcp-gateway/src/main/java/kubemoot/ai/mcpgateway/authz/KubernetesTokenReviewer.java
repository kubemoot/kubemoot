package kubemoot.ai.mcpgateway.authz;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import com.fasterxml.jackson.databind.node.ArrayNode;
import com.fasterxml.jackson.databind.node.ObjectNode;

import javax.net.ssl.SSLContext;
import javax.net.ssl.TrustManagerFactory;
import java.io.IOException;
import java.io.InputStream;
import java.net.URI;
import java.net.http.HttpClient;
import java.net.http.HttpRequest;
import java.net.http.HttpResponse;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.security.GeneralSecurityException;
import java.security.KeyStore;
import java.security.cert.Certificate;
import java.security.cert.CertificateFactory;
import java.time.Duration;
import java.util.ArrayList;
import java.util.List;
import java.util.concurrent.atomic.AtomicReference;

/**
 * Asks the cluster's API server for a TokenReview with the JDK's HTTP client: no Kubernetes
 * library, no reflection, the request and the answer are built and read as trees. The request
 * carries the gateway's own projected ServiceAccount token (read on every call, because the kubelet
 * rotates it) and trusts the in-cluster CA. An address that is plain http (a test) skips TLS.
 */
public class KubernetesTokenReviewer implements TokenReviewer {

    private static final String API_VERSION = "authentication.k8s.io/v1";
    static final String REVIEW_PATH = "/apis/" + API_VERSION + "/tokenreviews";
    private static final Duration TIMEOUT = Duration.ofSeconds(5);
    private static final String HTTP_SCHEME = "http://";

    private final ObjectMapper mapper;
    private final String apiServer;
    private final Path ownTokenFile;
    private final Path caFile;
    private final AtomicReference<HttpClient> client = new AtomicReference<>();

    public KubernetesTokenReviewer(ObjectMapper mapper, String apiServer, Path ownTokenFile, Path caFile) {
        this.mapper = mapper;
        this.apiServer = apiServer.endsWith("/") ? apiServer.substring(0, apiServer.length() - 1) : apiServer;
        this.ownTokenFile = ownTokenFile;
        this.caFile = caFile;
    }

    @Override
    public Review review(String token, String audience) {
        try {
            HttpRequest request = HttpRequest.newBuilder(URI.create(apiServer + REVIEW_PATH))
                    .timeout(TIMEOUT)
                    .header("Content-Type", "application/json")
                    .header("Authorization", "Bearer " + Files.readString(ownTokenFile, StandardCharsets.UTF_8).strip())
                    .POST(HttpRequest.BodyPublishers.ofString(mapper.writeValueAsString(body(token, audience))))
                    .build();
            HttpResponse<String> response = http().send(request, HttpResponse.BodyHandlers.ofString());
            if (response.statusCode() / 100 != 2) {
                throw unavailable("the API server answered HTTP " + response.statusCode(), null);
            }
            return parse(mapper.readTree(response.body()));
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
            throw unavailable("the check was interrupted", e);
        } catch (IOException | GeneralSecurityException | IllegalArgumentException e) {
            throw unavailable("the API server could not be asked (" + e.getClass().getSimpleName() + ")", e);
        }
    }

    private static ObjectNode body(String token, String audience) {
        ObjectNode root = new ObjectNode(com.fasterxml.jackson.databind.node.JsonNodeFactory.instance);
        root.put("apiVersion", API_VERSION);
        root.put("kind", "TokenReview");
        ObjectNode spec = root.putObject("spec");
        spec.put("token", token);
        spec.putArray("audiences").add(audience);
        return root;
    }

    static Review parse(JsonNode root) {
        JsonNode status = root.path("status");
        List<String> audiences = new ArrayList<>();
        JsonNode listed = status.path("audiences");
        if (listed instanceof ArrayNode array) {
            array.forEach(a -> audiences.add(a.asText()));
        }
        return new Review(status.path("authenticated").asBoolean(false), status.path("user").path("username").asText(""),
                audiences);
    }

    private static Refusal unavailable(String why, Throwable cause) {
        return new Refusal(503, "refused: the caller could not be verified, " + why, cause);
    }

    private HttpClient http() throws IOException, GeneralSecurityException {
        HttpClient current = client.get();
        if (current == null) {
            HttpClient.Builder builder = HttpClient.newBuilder().connectTimeout(TIMEOUT);
            if (!apiServer.startsWith(HTTP_SCHEME)) {
                builder.sslContext(trusting(caFile));
            }
            current = builder.build();
            client.set(current);
        }
        return current;
    }

    private static SSLContext trusting(Path caFile) throws IOException, GeneralSecurityException {
        KeyStore store = KeyStore.getInstance(KeyStore.getDefaultType());
        store.load(null, null);
        try (InputStream in = Files.newInputStream(caFile)) {
            int index = 0;
            for (Certificate cert : CertificateFactory.getInstance("X.509").generateCertificates(in)) {
                store.setCertificateEntry("ca-" + index++, cert);
            }
        }
        TrustManagerFactory factory = TrustManagerFactory.getInstance(TrustManagerFactory.getDefaultAlgorithm());
        factory.init(store);
        SSLContext context = SSLContext.getInstance("TLS");
        context.init(null, factory.getTrustManagers(), null);
        return context;
    }
}
