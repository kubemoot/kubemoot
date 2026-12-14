package ai.kubemoot.agent.modelserver;

import ai.kubemoot.agent.logging.LogContent;
import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import jakarta.enterprise.context.ApplicationScoped;
import jakarta.inject.Inject;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

import java.net.URI;
import java.net.http.HttpClient;
import java.net.http.HttpRequest;
import java.net.http.HttpResponse;
import java.time.Duration;

/**
 * Asks the agent's own static endpoint what it serves, on the degraded path where no
 * server state reaches the runtime (NATS stalled, operator restart window).
 *
 * <p>The question goes to {@code GET <chat base url>/models}, the call every
 * OpenAI-compatible server answers (Ollama, vLLM, a hosted endpoint), so the answer
 * does not depend on the engine. Engine-specific calls ({@code /api/ps},
 * {@code /api/tags}) stay in the operator's engine adapters.</p>
 *
 * <p>There is no fit gate here. The model list carries no memory figure, and with no
 * server state the runtime has no accelerator total to compare one with, so a fit
 * decision on this path never had the numbers it needs. The probe answers the one
 * question the list can: is the server reachable and does it serve the model.</p>
 *
 * <p>GraalVM native: the JDK {@code HttpClient} and {@code readTree} navigation only;
 * no record deserialization, no reflection configuration.</p>
 */
@ApplicationScoped
public class StaticEndpointProber {

    private static final Logger log = LoggerFactory.getLogger(StaticEndpointProber.class);

    /** Timeout for the metadata call. Short: this is a listing, not inference. */
    static final Duration PROBE_TIMEOUT = Duration.ofSeconds(5);

    /** What the model list says about one model. */
    public enum Serving {
        /** The server is reachable and lists the model. */
        SERVES,
        /** The server is reachable and does not list the model. */
        NOT_LISTED,
        /** The server did not answer with a model list. */
        UNREACHABLE
    }

    private final ObjectMapper objectMapper;
    private final HttpClient httpClient;
    private final Duration timeout;

    @Inject
    public StaticEndpointProber(ObjectMapper objectMapper) {
        this(objectMapper, HttpClient.newBuilder().connectTimeout(PROBE_TIMEOUT).build());
    }

    /** For tests: a caller-supplied HttpClient. */
    StaticEndpointProber(ObjectMapper objectMapper, HttpClient httpClient) {
        this(objectMapper, httpClient, PROBE_TIMEOUT);
    }

    /** For tests: a caller-supplied HttpClient and the time the probe waits for an answer. */
    StaticEndpointProber(ObjectMapper objectMapper, HttpClient httpClient, Duration timeout) {
        this.objectMapper = objectMapper;
        this.httpClient = httpClient;
        this.timeout = timeout;
    }

    /**
     * Whether the server behind {@code chatBaseUrl} (the OpenAI-compatible base, for
     * example {@code http://host:8000/v1}) lists {@code model}. Never throws.
     */
    public Serving serves(String chatBaseUrl, String model) {
        if (isBlank(chatBaseUrl) || isBlank(model)) {
            return Serving.UNREACHABLE;
        }
        JsonNode body = getJson(trimTrailingSlashes(chatBaseUrl) + "/models");
        if (body == null || !body.path("data").isArray()) {
            return Serving.UNREACHABLE;
        }
        for (JsonNode entry : body.path("data")) {
            if (model.equals(entry.path("id").asText(""))) {
                return Serving.SERVES;
            }
        }
        return Serving.NOT_LISTED;
    }

    private static boolean isBlank(String value) {
        return value == null || value.isBlank();
    }

    private static String trimTrailingSlashes(String url) {
        int end = url.length();
        while (end > 0 && url.charAt(end - 1) == '/') {
            end--;
        }
        return url.substring(0, end);
    }

    /** GET and parse as a JSON tree; null on any HTTP or IO failure. */
    private JsonNode getJson(String url) {
        try {
            var request = HttpRequest.newBuilder().uri(URI.create(url)).timeout(timeout).GET().build();
            var response = httpClient.send(request, HttpResponse.BodyHandlers.ofString());
            if (response.statusCode() != 200) {
                log.debug("GET {} returned HTTP {}", url, response.statusCode());
                return null;
            }
            return objectMapper.readTree(response.body());
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
            return null;
        } catch (Exception e) {
            log.debug("GET {} failed: {}", url, LogContent.reason(e));
            return null;
        }
    }
}
