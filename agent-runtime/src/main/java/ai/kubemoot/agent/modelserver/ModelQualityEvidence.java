package ai.kubemoot.agent.modelserver;

import ai.kubemoot.agent.logging.LogContent;
import ai.kubemoot.agent.nats.NatsLink;
import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import io.nats.client.Connection;
import io.nats.client.KeyValue;
import jakarta.enterprise.context.ApplicationScoped;
import jakarta.inject.Inject;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

import java.util.HashMap;
import java.util.Map;
import java.util.Optional;
import java.util.concurrent.Executor;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.concurrent.atomic.AtomicReference;
import java.util.function.LongSupplier;
import java.util.function.Supplier;

/**
 * What fitness runs measured about each model build for each kind of work, read from the
 * NATS KV bucket {@value #BUCKET} (bus schema ModelQuality, key {@code <build id>.<work>}).
 *
 * <p>The bucket is read as a whole into a snapshot that is refreshed at most every
 * {@value #REFRESH_MS} ms on a background thread, so a call never waits on NATS. Until the
 * first read finishes, and while a read fails, the last snapshot answers (empty before
 * the first), so a build that is absent from every server keeps its evidence and a build that
 * returns has it at once. Evidence is keyed by build, never by server.</p>
 */
@ApplicationScoped
public class ModelQualityEvidence {

    private static final Logger log = LoggerFactory.getLogger(ModelQualityEvidence.class);

    /** NATS KV bucket name; created by the operator's nats-streams-job. */
    public static final String BUCKET = "kubemoot_model_quality";

    /** How long a snapshot answers before the next read is started. */
    static final long REFRESH_MS = 60_000L;

    private final Supplier<Map<String, QualityBlend.Evidence>> loader;
    private final LongSupplier clock;
    private final Executor reader;
    private final AtomicBoolean reading = new AtomicBoolean();
    private final AtomicReference<Map<String, QualityBlend.Evidence>> snapshot = new AtomicReference<>(Map.of());
    private volatile long readAt = -1_000_000_000_000L;

    @Inject
    public ModelQualityEvidence(NatsLink natsProvider, ObjectMapper mapper) {
        this(() -> readBucket(natsProvider, mapper), System::currentTimeMillis, backgroundReader());
    }

    /** A view over fixed results, read from no bucket: for tests and embedding. */
    public static ModelQualityEvidence fixed(Map<String, QualityBlend.Evidence> results) {
        return new ModelQualityEvidence(() -> results, () -> 0L, Runnable::run);
    }

    /** For tests: {@code loader} returns the whole bucket or throws; {@code reader} runs the read. */
    ModelQualityEvidence(Supplier<Map<String, QualityBlend.Evidence>> loader, LongSupplier clock, Executor reader) {
        this.loader = loader;
        this.clock = clock;
        this.reader = reader;
    }

    private static Executor backgroundReader() {
        return r -> {
            Thread t = new Thread(r, "model-quality-evidence");
            t.setDaemon(true);
            t.start();
        };
    }

    /** The evidence for a build and a kind of work, from the latest snapshot; empty when there is none. */
    public Optional<QualityBlend.Evidence> of(String buildId, String work) {
        refreshIfDue();
        return Optional.ofNullable(snapshot.get().get(key(buildId, work)));
    }

    /** The key of a build's entry for a kind of work, as the fitness runner writes it. */
    public static String key(String buildId, String work) {
        return ModelKeys.token(buildId) + "." + work;
    }

    private void refreshIfDue() {
        long now = clock.getAsLong();
        if (now - readAt < REFRESH_MS || !reading.compareAndSet(false, true)) {
            return;
        }
        readAt = now;
        try {
            reader.execute(this::refresh);
        } catch (RuntimeException e) {
            reading.set(false);
        }
    }

    private void refresh() {
        try {
            snapshot.set(Map.copyOf(loader.get()));
        } catch (Exception e) {
            log.debug("Reading {} failed, keeping the last evidence: {}", BUCKET, LogContent.reason(e));
        } finally {
            reading.set(false);
        }
    }

    private static Map<String, QualityBlend.Evidence> readBucket(NatsLink natsProvider, ObjectMapper mapper) {
        Connection conn = natsProvider == null ? null : natsProvider.getConnection();
        if (conn == null) {
            throw new IllegalStateException("no NATS connection");
        }
        try {
            KeyValue kv = conn.keyValue(BUCKET);
            Map<String, QualityBlend.Evidence> out = new HashMap<>();
            for (String key : kv.keys()) {
                var entry = kv.get(key);
                if (entry != null && entry.getValue() != null) {
                    parse(key, mapper.readTree(entry.getValue()), out);
                }
            }
            return out;
        } catch (Exception e) {
            throw new IllegalStateException("cannot read " + BUCKET + ": " + LogContent.reason(e), e);
        }
    }

    /** Adds the entry's counts under its key; an entry with no results or an impossible count is skipped. */
    static void parse(String key, JsonNode node, Map<String, QualityBlend.Evidence> out) {
        long count = node.path("count").asLong(0L);
        long right = node.path("right").asLong(0L);
        if (count > 0 && right >= 0 && right <= count) {
            out.put(key, new QualityBlend.Evidence(count, right));
        }
    }
}
