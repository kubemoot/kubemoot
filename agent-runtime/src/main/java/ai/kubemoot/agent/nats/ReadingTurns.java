package ai.kubemoot.agent.nats;

import java.util.concurrent.ArrayBlockingQueue;
import java.util.concurrent.RejectedExecutionException;
import java.util.concurrent.ThreadPoolExecutor;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicInteger;

/**
 * The threads an agent runs its reading turns on: {@link ReadingOrder#AT_ONCE} of them, apart from the
 * pool that carries heartbeats, cleanup and the other turns, so long readings starve none of them. A
 * turn beyond that waits for a free thread in a queue as long as the pool; a turn beyond the queue is
 * refused, and the caller says so on the thread.
 */
final class ReadingTurns {

    private final ThreadPoolExecutor pool;

    ReadingTurns() {
        var number = new AtomicInteger();
        pool = new ThreadPoolExecutor(ReadingOrder.AT_ONCE, ReadingOrder.AT_ONCE, 0L, TimeUnit.MILLISECONDS,
                new ArrayBlockingQueue<>(ReadingOrder.AT_ONCE), task -> {
                    var thread = new Thread(task, "reading-turn-" + number.incrementAndGet());
                    thread.setDaemon(true);
                    return thread;
                });
    }

    /** Runs {@code turn} when a thread is free; false when there is no room for it. */
    boolean offer(Runnable turn) {
        try {
            pool.execute(turn);
            return true;
        } catch (RejectedExecutionException e) {
            return false;
        }
    }

    /**
     * Takes no more turns and starts none that waits: their messages stay unacknowledged and are
     * delivered again. The turns under way are left to end.
     */
    void shutdown() {
        pool.getQueue().clear();
        pool.shutdown();
    }

    /** True when every turn ended within {@code seconds} of a shutdown. */
    boolean awaitTermination(long seconds) throws InterruptedException {
        return pool.awaitTermination(seconds, TimeUnit.SECONDS);
    }
}
