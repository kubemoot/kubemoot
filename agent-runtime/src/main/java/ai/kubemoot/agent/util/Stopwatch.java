package ai.kubemoot.agent.util;

/**
 * The start of a timed span. The elapsed time comes from the monotonic clock, so a
 * wall-clock step (NTP, a VM resume) can never make a duration negative or stretch it;
 * the wall-clock instant the span began is kept only as a timestamp to report.
 */
public final class Stopwatch {

    private static final long NANOS_PER_MS = 1_000_000L;

    private final long startedAtMs;
    private final long startNanos;

    private Stopwatch(long startedAtMs, long startNanos) {
        this.startedAtMs = startedAtMs;
        this.startNanos = startNanos;
    }

    /** Starts timing now. */
    public static Stopwatch start() {
        return new Stopwatch(System.currentTimeMillis(), System.nanoTime());
    }

    /** Milliseconds since the start, never negative. */
    public long elapsedMs() {
        return elapsedNanos() / NANOS_PER_MS;
    }

    /** Whether at least {@code limitMs} milliseconds have passed since the start. */
    public boolean passed(long limitMs) {
        return elapsedNanos() >= limitMs * NANOS_PER_MS;
    }

    /** The wall-clock time the span began, in epoch milliseconds: a label, never a measure. */
    public long startedAtMs() {
        return startedAtMs;
    }

    private long elapsedNanos() {
        return Math.max(System.nanoTime() - startNanos, 0L);
    }
}
