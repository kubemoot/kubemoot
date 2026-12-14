package ai.kubemoot.placement;

import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.util.HashMap;
import java.util.Map;
import java.util.Optional;
import java.util.concurrent.atomic.AtomicInteger;

/** A {@link BudgetStore} in a map with NATS's revision rules; a rival write can be injected before a CAS. */
class InMemoryBudgetStore implements BudgetStore {

    private final Map<String, Entry> entries = new HashMap<>();
    private long revision;
    private Runnable beforeNextWrite;
    private boolean failing;
    final AtomicInteger conflicts = new AtomicInteger();

    synchronized void putLimits(String namespace, String json) {
        entries.put(namespace + ".limits", new Entry(json.getBytes(StandardCharsets.UTF_8), ++revision));
    }

    synchronized void remove(String key) {
        entries.remove(key);
    }

    /** The JSON held under {@code key}, or null. */
    synchronized String text(String key) {
        Entry e = entries.get(key);
        return e == null ? null : new String(e.value(), StandardCharsets.UTF_8);
    }

    /** Runs {@code rival} once, just before the next compare-and-set, as a second writer would. */
    synchronized void rivalBeforeNextWrite(Runnable rival) {
        beforeNextWrite = rival;
    }

    synchronized void fail() {
        failing = true;
    }

    @Override
    public synchronized Optional<Entry> get(String key) throws IOException {
        if (failing) {
            throw new IOException("bucket unreadable");
        }
        return Optional.ofNullable(entries.get(key));
    }

    @Override
    public synchronized boolean create(String key, byte[] value) {
        rival();
        if (entries.containsKey(key)) {
            conflicts.incrementAndGet();
            return false;
        }
        entries.put(key, new Entry(value, ++revision));
        return true;
    }

    @Override
    public synchronized boolean update(String key, byte[] value, long expected) {
        rival();
        Entry held = entries.get(key);
        if (held == null || held.revision() != expected) {
            conflicts.incrementAndGet();
            return false;
        }
        entries.put(key, new Entry(value, ++revision));
        return true;
    }

    private void rival() {
        Runnable r = beforeNextWrite;
        beforeNextWrite = null;
        if (r != null) {
            r.run();
        }
    }

    /** A writer other than the meter: replaces the use as another replica would. */
    synchronized void foreignUsed(String namespace, String json) {
        entries.put(namespace + ".used", new Entry(json.getBytes(StandardCharsets.UTF_8), ++revision));
    }
}
