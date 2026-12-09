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
 */
final class AckKeeper implements AutoCloseable {

    private static final Logger log = LoggerFactory.getLogger(AckKeeper.class);
    /** How many in-progress acknowledgements fall in one AckWait: one lost or late still leaves two. */
    static final int PER_ACK_WAIT = 3;
    private static final Duration SHORTEST = Duration.ofMillis(10);

    private static final ScheduledExecutorService SCHEDULER = Executors.newSingleThreadScheduledExecutor(r -> {
        Thread t = new Thread(r, "request-queue-keepalive");
        t.setDaemon(true);
        return t;
    });

    private final ScheduledFuture<?> task;

    private AckKeeper(ScheduledFuture<?> task) {
        this.task = task;
    }

    /** Starts acknowledging {@code msg} as in progress, {@link #PER_ACK_WAIT} times per {@code ackWait}. */
    static AckKeeper start(Message msg, Duration ackWait) {
        Duration every = ackWait.dividedBy(PER_ACK_WAIT);
        if (every.compareTo(SHORTEST) < 0) {
            every = SHORTEST;
        }
        return new AckKeeper(SCHEDULER.scheduleWithFixedDelay(() -> touch(msg), every.toMillis(), every.toMillis(),
                TimeUnit.MILLISECONDS));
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
    public void close() {
        task.cancel(false);
    }
}
