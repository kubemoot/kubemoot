package ai.kubemoot.agent.chat;

/**
 * Marks the thread that runs a recheck turn: while it is bound, the tool loop gives a call that repeats
 * an earlier call of this agent in the thread (same tool, same arguments) the stored result of that
 * call instead of running the tool again. A call with other arguments runs as usual. Bound with
 * try-with-resources, so a normal turn never re-reads.
 */
public final class RecheckScope implements AutoCloseable {

    private static final ThreadLocal<Boolean> ACTIVE = new ThreadLocal<>();

    private final Boolean previous;

    private RecheckScope(Boolean previous) {
        this.previous = previous;
    }

    /** Binds a recheck turn to this thread. */
    public static RecheckScope bind() {
        var scope = new RecheckScope(ACTIVE.get());
        ACTIVE.set(Boolean.TRUE);
        return scope;
    }

    /** True while a recheck turn runs on this thread. */
    public static boolean active() {
        return Boolean.TRUE.equals(ACTIVE.get());
    }

    @Override
    public void close() {
        if (previous == null) {
            ACTIVE.remove();
        } else {
            ACTIVE.set(previous);
        }
    }
}
