package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.logging.LogContent;
import io.nats.client.Message;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

import java.time.Duration;
import java.util.concurrent.Executors;
import java.util.concurrent.ScheduledExecutorService;
import java.util.concurrent.ScheduledFuture;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicReference;
import java.util.function.LongSupplier;

/**
 * Tells the queue that a request is still being worked on, for as long as it is.
 *
 * <p>The request queue hands a crew one request at a time and offers it again when it hears nothing
 * for the consumer's AckWait. That wait is short (a minute), so a coordinator that died holding the
 * request frees the queue within it. A coordinator that is alive and in the middle of a long
 * discussion says so: while this is open it sends an in-progress acknowledgement, which restarts
 * the wait, a few times per AckWait. The request is never offered twice while its coordinator
 * lives, however long the discussion runs, and the moment the coordinator stops the
 * acknowledgements stop and the wait runs out.</p>
 *
 * <p>Alive is not the same as working. A coordinator whose discussion has shown no progress (the
 * orchestrator saw no phase change, agent signal or heartbeat) for {@link #WEDGED_AFTER_ACK_WAITS}
 * AckWaits is wedged: the keeper stops and returns the request to the queue, so a live but stuck
 * coordinator does not hold the crew's one slot. Whoever holds the keeper then must not
 * acknowledge the request, which is no longer its own ({@link #wedged()}).</p>
 */
final class AckKeeper implements AutoCloseable {

    private static final Logger log = LoggerFactory.getLogger(AckKeeper.class);
    /** How many in-progress acknowledgements fall in one AckWait: one lost or late still leaves two. */
    static final int PER_ACK_WAIT = 3;
    /** How many AckWaits without progress make a discussion wedged. */
    static final int WEDGED_AFTER_ACK_WAITS = 3;
    private static final Duration SHORTEST = Duration.ofMillis(10);

    private static final ScheduledExecutorService SCHEDULER = Executors.newSingleThreadScheduledExecutor(r -> {
        Thread t = new Thread(r, "request-queue-keepalive");
        t.setDaemon(true);
        return t;
    });

    private enum State { OPEN, CLOSED, WEDGED }

    private final Message msg;
    private final long wedgedAfterMillis;
    private final long startedMillis;
    private final LongSupplier progressMillis;
    private final LongSupplier clock;
    private final Runnable onWedged;
    /** One claim on the request: whoever moves it out of OPEN first, the owner (close) or the keeper (wedged), keeps it. */
    private final AtomicReference<State> state = new AtomicReference<>(State.OPEN);
    private final AtomicReference<ScheduledFuture<?>> task = new AtomicReference<>();

    private AckKeeper(Message msg, Duration ackWait, LongSupplier progressMillis, LongSupplier clock, Runnable onWedged) {
        this.msg = msg;
        this.wedgedAfterMillis = ackWait.toMillis() * WEDGED_AFTER_ACK_WAITS;
        this.progressMillis = progressMillis;
        this.clock = clock;
        this.onWedged = onWedged;
        this.startedMillis = clock.getAsLong();
    }

    /** As {@link #start(Message, Duration, LongSupplier, Runnable)}, with nothing done locally when wedged. */
    static AckKeeper start(Message msg, Duration ackWait, LongSupplier progressMillis) {
        return start(msg, ackWait, progressMillis, () -> { });
    }

    /**
     * Starts acknowledging {@code msg} as in progress, {@link #PER_ACK_WAIT} times per {@code ackWait},
     * for as long as {@code progressMillis} (the wall-clock time of the discussion's last progress) moves.
     * When the discussion is wedged the request is returned and {@code onWedged} ends the local work.
     */
    static AckKeeper start(Message msg, Duration ackWait, LongSupplier progressMillis, Runnable onWedged) {
        AckKeeper keeper = new AckKeeper(msg, ackWait, progressMillis, System::currentTimeMillis, onWedged);
        long every = Math.max(ackWait.dividedBy(PER_ACK_WAIT).toMillis(), SHORTEST.toMillis());
        keeper.task.set(SCHEDULER.scheduleWithFixedDelay(keeper::tick, every, every, TimeUnit.MILLISECONDS));
        return keeper;
    }

    /** A keeper that is ticked by hand against {@code clock} (tests). */
    static AckKeeper manual(Message msg, Duration ackWait, LongSupplier progressMillis, LongSupplier clock) {
        return manual(msg, ackWait, progressMillis, clock, () -> { });
    }

    static AckKeeper manual(Message msg, Duration ackWait, LongSupplier progressMillis, LongSupplier clock,
                            Runnable onWedged) {
        return new AckKeeper(msg, ackWait, progressMillis, clock, onWedged);
    }

    /** True once no more acknowledgements will be sent: closed or wedged. */
    boolean stopped() {
        return state.get() != State.OPEN;
    }

    /**
     * True once the discussion was found wedged and the request returned to the queue. Read it after
     * {@link #close()}: close waits for a wedged return in progress, so the answer is then final.
     */
    boolean wedged() {
        return state.get() == State.WEDGED;
    }

    /** One beat: tell the queue the request is alive, or, when the discussion is wedged, give it back. */
    void tick() {
        if (state.get() != State.OPEN) {
            return;
        }
        long idle = clock.getAsLong() - Math.max(startedMillis, progressMillis.getAsLong());
        if (idle <= wedgedAfterMillis) {
            touch(msg);
            return;
        }
        giveBack(idle);
    }

    // Under the lock close() takes too, so a close that loses the claim returns only once the request
    // was nak'd and the local work ended, and one that wins it is never followed by a nak.
    private synchronized void giveBack(long idle) {
        if (!state.compareAndSet(State.OPEN, State.WEDGED)) {
            return;
        }
        log.warn("The discussion made no progress for {} ms; returning the request to the queue", idle);
        cancel();
        try {
            msg.nak();
        } catch (Exception e) {
            log.warn("Could not return the wedged request ({}); it redelivers when its ack wait runs out",
                    LogContent.reason(e));
        }
        onWedged.run();
    }

    private void cancel() {
        ScheduledFuture<?> t = task.get();
        if (t != null) {
            t.cancel(false);
        }
    }

    private static void touch(Message msg) {
        try {
            msg.inProgress();
        } catch (Exception e) {
            // The next tick tries again; if the connection is gone the wait runs out and the next consumer takes it.
            log.warn("Could not tell the queue the request is still in progress: {}", LogContent.reason(e));
        }
    }

    /** Stops acknowledging: the request was answered, returned or given up. */
    @Override
    public synchronized void close() {
        state.compareAndSet(State.OPEN, State.CLOSED);
        cancel();
    }
}
