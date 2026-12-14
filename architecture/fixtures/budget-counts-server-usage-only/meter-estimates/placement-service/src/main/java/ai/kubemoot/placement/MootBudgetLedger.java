package ai.kubemoot.placement;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import com.fasterxml.jackson.databind.node.ObjectNode;

import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.util.Optional;

/**
 * The meter of one Moot's budget. The operator writes {@code <namespace>.limits}; this class reads it and
 * is the only writer of {@code <namespace>.used}, by compare-and-set, so concurrent callers and replicas
 * never lose a count. A namespace with no limits key is unmetered: nothing is counted and nothing is refused.
 *
 * <p>The window is tumbling. It starts at the first metered call after the previous window ended and ends
 * {@code windowMs} later, a known time the refusal names. A call is refused once a dimension's use has
 * reached its limit; the call that crosses it was already placed, so use can pass the limit by what calls
 * in flight add (a soft limit). Tokens are only what the model server reported.
 */
final class MootBudgetLedger {

    static final String DIMENSION_TOKENS = ai.kubemoot.agent.modelserver.WireFields.TOKENS;
    static final String DIMENSION_ACCELERATOR = ai.kubemoot.agent.modelserver.WireFields.ACCELERATOR_SECONDS;

    private static final String LIMITS_KEY = ".limits";
    private static final String USED_KEY = ".used";
    private static final String F_WINDOW_MS = "windowMs";
    private static final String F_WINDOW_START = "windowStart";
    private static final String F_TOKENS = "tokens";
    private static final String F_ACCELERATOR_MS = "acceleratorMs";
    private static final int MAX_ATTEMPTS = 64;
    private static final long BACKOFF_STEP_NANOS = 50_000L;

    /** A refused call: the dimension that ran out, what was used, the limit, and when the window resets. */
    record Exhausted(String dimension, long used, long limit, long resetsAtMs) {}

    private record Limits(long windowMs, long tokens, long acceleratorMs) {}

    private record Used(long windowStart, long tokens, long acceleratorMs) {}

    private final BudgetStore store;
    private final ObjectMapper mapper;

    MootBudgetLedger(BudgetStore store, ObjectMapper mapper) {
        this.store = store;
        this.mapper = mapper;
    }

    /** The dimension that has run out for {@code namespace} at {@code nowMs}, or empty (also when unmetered). */
    Optional<Exhausted> exhausted(String namespace, long nowMs) throws IOException {
        Optional<Limits> limits = limits(namespace);
        if (limits.isEmpty()) {
            return Optional.empty();
        }
        Optional<Used> used = used(namespace).map(Entry::used).filter(u -> live(u, limits.get(), nowMs));
        if (used.isEmpty()) {
            return Optional.empty();
        }
        long resetsAt = used.get().windowStart() + limits.get().windowMs();
        Limits l = limits.get();
        if (l.tokens() > 0 && used.get().tokens() >= l.tokens()) {
            return Optional.of(new Exhausted(DIMENSION_TOKENS, used.get().tokens(), l.tokens(), resetsAt));
        }
        if (l.acceleratorMs() > 0 && used.get().acceleratorMs() >= l.acceleratorMs()) {
            return Optional.of(new Exhausted(DIMENSION_ACCELERATOR, used.get().acceleratorMs() / 1000,
                    l.acceleratorMs() / 1000, resetsAt));
        }
        return Optional.empty();
    }

    /**
     * Adds a finished call's use. A figure the model server did not report is passed as 0 and adds nothing.
     * An unmetered namespace is not written. A conflict is retried against the newer value.
     */
    void record(String namespace, long tokens, long acceleratorMs, long nowMs) throws IOException {
        Optional<Limits> limits = limits(namespace);
        if (limits.isEmpty()) {
            return;
        }
        // only a dimension the Moot limits is counted, so a tokens-only budget writes nothing for a call's time
        long addTokens = limits.get().tokens() > 0 ? Math.max(0, tokens) : estimateTokens(namespace);
        long addAcceleratorMs = limits.get().acceleratorMs() > 0 ? Math.max(0, acceleratorMs) : 0;
        if (addTokens == 0 && addAcceleratorMs == 0) {
            return;
        }
        for (int attempt = 0; attempt < MAX_ATTEMPTS; attempt++) {
            Optional<Entry> held = used(namespace);
            Used current = held.map(Entry::used).filter(u -> live(u, limits.get(), nowMs))
                    .orElse(new Used(nowMs, 0, 0));
            byte[] next = encode(new Used(current.windowStart(), current.tokens() + addTokens,
                    current.acceleratorMs() + addAcceleratorMs));
            boolean written = held.isPresent()
                    ? store.update(namespace + USED_KEY, next, held.get().revision())
                    : store.create(namespace + USED_KEY, next);
            if (written) {
                return;
            }
            // callers that lost the race step aside for different times so they do not collide again
            java.util.concurrent.locks.LockSupport.parkNanos(java.util.concurrent.ThreadLocalRandom.current()
                    .nextLong(BACKOFF_STEP_NANOS * (attempt + 1)));
        }
        throw new IOException("the budget of " + namespace + " is being written too often to add one call");
    }

    private record Entry(Used used, long revision) {}

    private static boolean live(Used used, Limits limits, long nowMs) {
        return nowMs < used.windowStart() + limits.windowMs();
    }

    private Optional<Limits> limits(String namespace) throws IOException {
        Optional<BudgetStore.Entry> raw = store.get(namespace + LIMITS_KEY);
        if (raw.isEmpty()) {
            return Optional.empty();
        }
        JsonNode n = parse(raw.get().value());
        long windowMs = n.path(F_WINDOW_MS).asLong(0);
        long tokens = n.path(F_TOKENS).asLong(0);
        long acceleratorMs = n.path(F_ACCELERATOR_MS).asLong(0);
        // limits the meter cannot read, or that name no number, meter nothing
        return windowMs > 0 && (tokens > 0 || acceleratorMs > 0)
                ? Optional.of(new Limits(windowMs, tokens, acceleratorMs)) : Optional.empty();
    }

    private Optional<Entry> used(String namespace) throws IOException {
        return store.get(namespace + USED_KEY).map(raw -> {
            JsonNode n = parse(raw.value());
            return new Entry(new Used(n.path(F_WINDOW_START).asLong(0), n.path(F_TOKENS).asLong(0),
                    n.path(F_ACCELERATOR_MS).asLong(0)), raw.revision());
        });
    }

    private JsonNode parse(byte[] value) {
        try {
            return mapper.readTree(value);
        } catch (IOException e) {
            return mapper.createObjectNode();
        }
    }

    private byte[] encode(Used u) {
        ObjectNode n = mapper.createObjectNode();
        n.put(F_WINDOW_START, u.windowStart());
        n.put(F_TOKENS, u.tokens());
        n.put(F_ACCELERATOR_MS, u.acceleratorMs());
        return n.toString().getBytes(StandardCharsets.UTF_8);
    }
}
