package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.context.ContextMeter;
import ai.kubemoot.agent.logging.LogContent;
import ai.kubemoot.agent.config.AgentProperties;
import ai.kubemoot.agent.modelserver.ModelBinding;
import io.quarkus.runtime.StartupEvent;
import jakarta.enterprise.context.ApplicationScoped;
import jakarta.enterprise.event.Observes;
import java.util.concurrent.atomic.AtomicReference;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

import java.time.Instant;
import java.util.concurrent.Executors;
import java.util.concurrent.ScheduledExecutorService;
import java.util.concurrent.TimeUnit;

/**
 * Publishes periodic heartbeats to NATS KV bucket for agent liveness tracking, keyed
 * {@code <namespace>.<agent>} (see {@link CrewScope#agentStateKey}).
 * Each record carries {@code intervalSeconds}, the period between beats, so consumers
 * derive staleness from the heartbeat itself.
 * Graceful no-op when NATS is unavailable (matches existing pattern).
 */
@ApplicationScoped
public class AgentHeartbeatService {

    private static final Logger log = LoggerFactory.getLogger(AgentHeartbeatService.class);

    /** Interval used when the configured one is not a positive number. */
    static final int FALLBACK_INTERVAL_SECONDS = 60;

    private final NatsConnectionProvider natsConnectionProvider;
    private final AgentProperties properties;
    private volatile Instant lastInference;
    private volatile boolean lastCallSucceeded = true;
    private final AtomicReference<ContextMeter> contextMeter = new AtomicReference<>();

    public AgentHeartbeatService(NatsConnectionProvider natsConnectionProvider,
                                  AgentProperties properties) {
        this.natsConnectionProvider = natsConnectionProvider;
        this.properties = properties;
    }

    void onStart(@Observes StartupEvent event) {
        if (!properties.heartbeat().enabled()) {
            log.info("Agent heartbeat disabled");
            return;
        }
        if (!natsConnectionProvider.isConfigured()) {
            log.info("NATS not configured — heartbeat disabled");
            return;
        }

        int intervalSeconds = effectiveIntervalSeconds();
        ScheduledExecutorService scheduler = Executors.newScheduledThreadPool(1,
                r -> Thread.ofVirtual().name("heartbeat").unstarted(r));
        scheduler.scheduleAtFixedRate(this::publishHeartbeat, intervalSeconds, intervalSeconds, TimeUnit.SECONDS);
        log.info("Agent heartbeat started: interval={}s, bucket={}", intervalSeconds,
                natsConnectionProvider.scope().stateBucket());
    }

    /** The configured interval, or the fallback when it is zero or negative. */
    int effectiveIntervalSeconds() {
        int configured = properties.heartbeat().intervalSeconds();
        return configured > 0 ? configured : FALLBACK_INTERVAL_SECONDS;
    }

    /**
     * Record the time of the last successful inference.
     * Called by ChatService after a successful LLM call.
     */
    public void recordInference() {
        lastInference = Instant.now();
    }

    /**
     * Record how the latest model call ended, from the outcome ChatService already sees. A failure
     * sets the heartbeat's model field false, a later success sets it true again.
     */
    public void recordCallOutcome(boolean succeeded) {
        lastCallSucceeded = succeeded;
    }

    /** False when the most recent model call failed; true before any call, as nothing has failed. */
    public boolean isModelHealthy() {
        return lastCallSucceeded;
    }

    /**
     * Report the context figures {@code meter} holds in each heartbeat. Until it has measured the
     * prompt and the tools the heartbeat carries no context.
     */
    public void reportContextFrom(ContextMeter meter) {
        this.contextMeter.set(meter);
    }

    void publishHeartbeat() {
        try {
            var conn = natsConnectionProvider.getConnection();
            if (conn == null) {
                return;
            }

            boolean natsConnected = natsConnectionProvider.isAvailable();
            boolean modelReady = isModelHealthy();
            String agentName = properties.agentName();
            String model = ModelBinding.modelName(properties.model().model());
            Instant now = Instant.now();
            Instant inference = lastInference;

            ContextMeter meter = contextMeter.get();
            String json = buildHeartbeatJson(
                    new Beat(agentName, now, natsConnected, modelReady, model, inference, effectiveIntervalSeconds()),
                    meter == null ? null : meter.snapshot().orElse(null));

            var scope = natsConnectionProvider.scope();
            conn.keyValue(scope.stateBucket()).put(scope.agentStateKey(agentName), json.getBytes());
        } catch (Exception e) {
            log.warn("Failed to publish heartbeat: {}", LogContent.reason(e));
        }
    }

    String buildHeartbeatJson(String agent, Instant timestamp, boolean nats, boolean ollama,
                               String model, Instant lastInferenceTime, int intervalSeconds) {
        return buildHeartbeatJson(new Beat(agent, timestamp, nats, ollama, model, lastInferenceTime, intervalSeconds), null);
    }

    /** What one heartbeat reports besides its context: who, when, what is reachable, the model, the last call and the period. */
    record Beat(String agent, Instant timestamp, boolean nats, boolean ollama, String model, Instant lastInferenceTime,
                int intervalSeconds) {
    }

    String buildHeartbeatJson(Beat beat, ContextMeter.Snapshot context) {
        String agent = beat.agent();
        Instant timestamp = beat.timestamp();
        boolean nats = beat.nats();
        boolean ollama = beat.ollama();
        String model = beat.model();
        Instant lastInferenceTime = beat.lastInferenceTime();
        int intervalSeconds = beat.intervalSeconds();
        var sb = new StringBuilder();
        sb.append("{\"agent\":\"").append(escapeJson(agent)).append("\"");
        sb.append(",\"timestamp\":\"").append(timestamp.toString()).append("\"");
        sb.append(",\"nats\":").append(nats);
        sb.append(",\"ollama\":").append(ollama);
        sb.append(",\"model\":\"").append(escapeJson(model)).append("\"");
        sb.append(",\"intervalSeconds\":").append(intervalSeconds);
        if (lastInferenceTime != null) {
            sb.append(",\"lastInference\":\"").append(lastInferenceTime.toString()).append("\"");
        }
        if (context != null) {
            appendContext(sb, context);
        }
        sb.append("}");
        return sb.toString();
    }

    /** The heartbeat's context object: sizes always, and a models entry only for a model with counted tokens. */
    private static void appendContext(StringBuilder sb, ContextMeter.Snapshot context) {
        sb.append(",\"context\":{\"promptChars\":").append(context.promptChars());
        sb.append(",\"toolChars\":").append(context.toolChars());
        sb.append(",\"tools\":").append(context.tools());
        if (!context.models().isEmpty()) {
            sb.append(",\"models\":[");
            String separator = "";
            for (var m : context.models()) {
                sb.append(separator).append("{\"name\":\"").append(escapeJson(m.name())).append("\"");
                sb.append(",\"lastPromptTokens\":").append(m.lastPromptTokens());
                sb.append(",\"avgPromptTokens\":").append(m.avgPromptTokens());
                sb.append(",\"samples\":").append(m.samples()).append("}");
                separator = ",";
            }
            sb.append("]");
        }
        sb.append("}");
    }

    private static String escapeJson(String s) {
        if (s == null) return "";
        return s.replace("\\", "\\\\").replace("\"", "\\\"");
    }
}
