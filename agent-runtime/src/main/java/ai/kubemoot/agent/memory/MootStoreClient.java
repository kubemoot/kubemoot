package ai.kubemoot.agent.memory;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import com.fasterxml.jackson.databind.node.ObjectNode;

import java.io.IOException;
import java.net.URI;
import java.net.http.HttpClient;
import java.net.http.HttpRequest;
import java.net.http.HttpResponse;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.time.Duration;
import java.time.Instant;
import java.util.concurrent.atomic.AtomicReference;

/**
 * The Moot store's API, as this runtime calls it: JSON over POST under {@code /v1}, authenticated
 * by the pod's projected ServiceAccount token. The token is read from its file on every request,
 * because the kubelet rotates it; it is sent as a bearer header and never stored, logged or put in
 * a request body.
 *
 * <p>Native-safe: the JDK HTTP client and Jackson trees ({@code readTree}), no reflection.
 */
public class MootStoreClient {

    /** The header the door's person assertion travels in. */
    static final String PERSON_ASSERTION_HEADER = "X-Kubemoot-Person-Assertion";

    /** How long the store's answer to {@code GET /v1/capabilities} is reused. */
    private static final Duration CAPABILITIES_TTL = Duration.ofMinutes(1);

    private final URI base;
    private final Path tokenFile;
    private final Duration timeout;
    private final ObjectMapper mapper;
    private final HttpClient http;

    private final AtomicReference<Cached> cached = new AtomicReference<>();

    /** The store's answer and when it was read, swapped as one value so a reader never pairs one with the other's time. */
    private record Cached(Capabilities value, Instant at) {
    }

    /** What the store says about itself. */
    public record Capabilities(boolean semanticRecall, int vectorDim, boolean people) {
    }

    /** A non-2xx answer; the status is the whole message, the body is never echoed. */
    public static class StoreException extends IOException {
        private final int status;

        StoreException(int status) {
            super("the store answered " + status);
            this.status = status;
        }

        public int status() {
            return status;
        }
    }

    public MootStoreClient(URI base, Path tokenFile, Duration timeout, ObjectMapper mapper) {
        this(base, tokenFile, timeout, mapper, HttpClient.newBuilder().connectTimeout(timeout).build());
    }

    MootStoreClient(URI base, Path tokenFile, Duration timeout, ObjectMapper mapper, HttpClient http) {
        this.base = base;
        this.tokenFile = tokenFile;
        this.timeout = timeout;
        this.mapper = mapper;
        this.http = http;
    }

    /** POSTs the body to the path and returns the answer's JSON tree. */
    public JsonNode post(String path, ObjectNode body) throws IOException, InterruptedException {
        return post(path, body, null);
    }

    /**
     * POSTs the body with the door's person assertion, which the store needs before it gives this
     * runtime a person's scope. The assertion is forwarded as it came: never altered, stored or logged.
     */
    public JsonNode post(String path, ObjectNode body, String personAssertion)
            throws IOException, InterruptedException {
        HttpRequest.Builder builder = request(path).header("Content-Type", "application/json");
        if (personAssertion != null && !personAssertion.isBlank()) {
            builder.header(PERSON_ASSERTION_HEADER, personAssertion);
        }
        HttpRequest request = builder
                .POST(HttpRequest.BodyPublishers.ofString(mapper.writeValueAsString(body), StandardCharsets.UTF_8))
                .build();
        return send(request);
    }

    /** The store's capabilities, reused for a minute. */
    public Capabilities capabilities() throws IOException, InterruptedException {
        Cached seen = cached.get();
        if (seen != null && Instant.now().isBefore(seen.at().plus(CAPABILITIES_TTL))) {
            return seen.value();
        }
        JsonNode n = send(request("/v1/capabilities").GET().build());
        Capabilities c = new Capabilities(n.path("semanticRecall").asBoolean(false), n.path("vectorDim").asInt(0),
                n.path("people").asBoolean(false));
        cached.set(new Cached(c, Instant.now()));
        return c;
    }

    private HttpRequest.Builder request(String path) throws IOException {
        String token = Files.readString(tokenFile, StandardCharsets.UTF_8).strip();
        // The path is appended, never resolved: resolving an absolute path would drop any prefix of the base URL.
        URI uri = URI.create(withoutTrailingSlashes(base.toString()) + path);
        return HttpRequest.newBuilder(uri).timeout(timeout).header("Authorization", "Bearer " + token);
    }

    /** The text without the slashes that end it, scanned once (a regular expression for it backtracks on a long run). */
    static String withoutTrailingSlashes(String s) {
        int end = s.length();
        while (end > 0 && s.charAt(end - 1) == '/') {
            end--;
        }
        return s.substring(0, end);
    }

    private JsonNode send(HttpRequest request) throws IOException, InterruptedException {
        HttpResponse<byte[]> response = http.send(request, HttpResponse.BodyHandlers.ofByteArray());
        if (response.statusCode() / 100 != 2) {
            throw new StoreException(response.statusCode());
        }
        return mapper.readTree(response.body());
    }
}
