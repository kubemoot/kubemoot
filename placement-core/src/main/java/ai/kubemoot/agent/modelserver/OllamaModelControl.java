package ai.kubemoot.agent.modelserver;

import com.fasterxml.jackson.databind.ObjectMapper;
import com.fasterxml.jackson.databind.node.ObjectNode;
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
 * Loads and unloads models on an Ollama server through {@code POST /api/generate}
 * with no prompt: {@code keep_alive: 0} unloads the model, and a request without
 * {@code keep_alive} loads it with the server's default keep-alive. This is the
 * only place the platform unloads a model.
 */
@ApplicationScoped
public class OllamaModelControl {

    private static final Logger log = LoggerFactory.getLogger(OllamaModelControl.class);
    private static final Duration UNLOAD_TIMEOUT = Duration.ofSeconds(30);
    private static final Duration LOAD_TIMEOUT = Duration.ofMinutes(5);

    private final ObjectMapper mapper;
    private final HttpClient http;

    @Inject
    public OllamaModelControl(ObjectMapper mapper) {
        this.mapper = mapper;
        this.http = HttpClient.newBuilder().connectTimeout(Duration.ofSeconds(10)).build();
    }

    /** Unloads {@code model} from the server at {@code endpoint}. Returns true on a 2xx answer. */
    public boolean unload(String endpoint, String model) {
        try {
            HttpResponse<Void> resp = http.send(request(endpoint, model, true, UNLOAD_TIMEOUT),
                    HttpResponse.BodyHandlers.discarding());
            boolean ok = resp.statusCode() / 100 == 2;
            log.info("Unloaded model {} on {} (status {})", model, endpoint, resp.statusCode());
            return ok;
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
            return false;
        } catch (Exception e) {
            log.warn("Unloading model {} on {} failed: {}", model, endpoint, e.getMessage());
            return false;
        }
    }

    /** Starts loading {@code model} on the server at {@code endpoint} without waiting for it. */
    public void startLoad(String endpoint, String model) {
        try {
            http.sendAsync(request(endpoint, model, false, LOAD_TIMEOUT), HttpResponse.BodyHandlers.discarding())
                    .whenComplete((r, e) -> log.info("Load of {} on {} finished ({})", model, endpoint,
                            e == null ? "status " + r.statusCode() : e.getMessage()));
            log.info("Started loading model {} on {} for a selected agent", model, endpoint);
        } catch (Exception e) {
            log.warn("Starting load of {} on {} failed: {}", model, endpoint, e.getMessage());
        }
    }

    /**
     * Asks the server to keep {@code model} loaded for good ({@code keep_alive: -1}), without
     * waiting. Ollama's OpenAI-compatible chat API takes no keep-alive, so every chat call
     * resets the model's expiry to the server's default; this native request sets it back.
     */
    public void keepResident(String endpoint, String model) {
        String key = endpoint + "|" + model;
        if (!admitKeepResident(key)) {
            return;
        }
        try {
            http.sendAsync(request(endpoint, model, KEEP_ALIVE_NEVER_EXPIRES, UNLOAD_TIMEOUT),
                            HttpResponse.BodyHandlers.discarding())
                    .whenComplete((r, e) -> {
                        keepResidentInFlight.remove(key);
                        log.debug("Kept {} resident on {} ({})", model, endpoint,
                                e == null ? "status " + r.statusCode() : e.getMessage());
                    });
        } catch (Exception e) {
            keepResidentInFlight.remove(key);
            log.warn("Keeping {} resident on {} failed: {}", model, endpoint, e.getMessage());
        }
    }

    /** At most one keep-alive request per server and model in flight, and one per interval. */
    static final Duration KEEP_RESIDENT_INTERVAL = Duration.ofSeconds(10);

    private final java.util.Set<String> keepResidentInFlight = java.util.concurrent.ConcurrentHashMap.newKeySet();
    private final java.util.Map<String, Long> keepResidentSentAtNanos = new java.util.concurrent.ConcurrentHashMap<>();
    private java.util.function.LongSupplier nanoClock = System::nanoTime;

    // Visible for testing
    void keepResidentInFlightForTest(String key, boolean inFlight) {
        if (inFlight) {
            keepResidentInFlight.add(key);
        } else {
            keepResidentInFlight.remove(key);
        }
    }

    // Visible for testing
    void useNanoClock(java.util.function.LongSupplier clock) {
        this.nanoClock = clock;
    }

    /** True, and counts the request as sent, when none is in flight for {@code key} and the interval has passed. */
    // Visible for testing
    boolean admitKeepResident(String key) {
        long now = nanoClock.getAsLong();
        boolean[] admitted = {false};
        keepResidentSentAtNanos.compute(key, (k, sentAt) -> {
            boolean due = sentAt == null || now - sentAt >= KEEP_RESIDENT_INTERVAL.toNanos();
            if (due && keepResidentInFlight.add(k)) {
                admitted[0] = true;
                return now;
            }
            return sentAt;
        });
        return admitted[0];
    }

    private static final int KEEP_ALIVE_NEVER_EXPIRES = -1;
    private static final int KEEP_ALIVE_UNLOAD = 0;
    private static final int KEEP_ALIVE_DEFAULT = 1;

    // Visible for testing
    String body(String model, boolean unload) throws Exception {
        return body(model, unload ? KEEP_ALIVE_UNLOAD : KEEP_ALIVE_DEFAULT);
    }

    /** The prompt-less request body: keep_alive is {@code keepAlive} unless it is {@link #KEEP_ALIVE_DEFAULT}. */
    String body(String model, int keepAlive) throws Exception {
        ObjectNode n = mapper.createObjectNode();
        n.put("model", model);
        if (keepAlive != KEEP_ALIVE_DEFAULT) {
            n.put("keep_alive", keepAlive);
        }
        return mapper.writeValueAsString(n);
    }

    private HttpRequest request(String endpoint, String model, boolean unload, Duration timeout) throws Exception {
        return request(endpoint, model, unload ? KEEP_ALIVE_UNLOAD : KEEP_ALIVE_DEFAULT, timeout);
    }

    private HttpRequest request(String endpoint, String model, int keepAlive, Duration timeout) throws Exception {
        return HttpRequest.newBuilder(URI.create(endpoint + "/api/generate"))
                .timeout(timeout)
                .header("Content-Type", "application/json")
                .POST(HttpRequest.BodyPublishers.ofString(body(model, keepAlive)))
                .build();
    }
}
