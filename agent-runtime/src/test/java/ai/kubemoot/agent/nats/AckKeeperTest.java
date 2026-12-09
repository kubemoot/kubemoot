package ai.kubemoot.agent.nats;

import io.nats.client.Message;
import org.junit.jupiter.api.Test;

import java.time.Duration;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicLong;

import static org.junit.jupiter.api.Assertions.assertDoesNotThrow;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.Mockito.atLeast;
import static org.mockito.Mockito.doAnswer;
import static org.mockito.Mockito.doThrow;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.never;
import static org.mockito.Mockito.times;
import static org.mockito.Mockito.verify;

/** A request being worked on is acknowledged as in progress while its discussion moves, until it is closed or wedged. */
class AckKeeperTest {

    private static final Duration ACK_WAIT = Duration.ofMillis(30);
    private static final long DEADLINE_SECONDS = 10;

    private static Message countingMessage(int expected, CountDownLatch reached) {
        Message msg = mock(Message.class);
        int[] seen = {0};
        try {
            doAnswer(inv -> {
                if (++seen[0] == expected) {
                    reached.countDown();
                }
                return null;
            }).when(msg).inProgress();
        } catch (Exception e) {
            throw new IllegalStateException(e);
        }
        return msg;
    }

    @Test
    void sendsInProgressSeveralTimesPerAckWaitWhileTheDiscussionMoves() throws Exception {
        var reached = new CountDownLatch(1);
        Message msg = countingMessage(AckKeeper.PER_ACK_WAIT * 2, reached);
        // The discussion moves at every beat, so it is never wedged however long it runs.
        try (var keeper = AckKeeper.start(msg, ACK_WAIT, System::currentTimeMillis)) {
            assertTrue(reached.await(DEADLINE_SECONDS, TimeUnit.SECONDS), "it acknowledged through two ack waits");
            assertFalse(keeper.wedged());
        }
    }

    @Test
    void stopsWhenClosed() throws Exception {
        var reached = new CountDownLatch(1);
        Message msg = countingMessage(1, reached);
        var keeper = AckKeeper.start(msg, ACK_WAIT, System::currentTimeMillis);
        assertTrue(reached.await(DEADLINE_SECONDS, TimeUnit.SECONDS));
        keeper.close();
        assertTrue(keeper.stopped(), "no beat is scheduled after close");
        assertFalse(keeper.wedged(), "closing is not wedging");
    }

    @Test
    void aFailedAcknowledgementDoesNotStopTheNextOne() throws Exception {
        Message msg = mock(Message.class);
        var twice = new CountDownLatch(2);
        doAnswer(inv -> {
            twice.countDown();
            throw new IllegalStateException("connection closed");
        }).when(msg).inProgress();
        try (var keeper = AckKeeper.start(msg, ACK_WAIT, System::currentTimeMillis)) {
            assertTrue(twice.await(DEADLINE_SECONDS, TimeUnit.SECONDS), "the beat after a failed one still comes");
            assertDoesNotThrow(keeper::tick);
        }
    }

    @Test
    void aDiscussionWithNoProgressForThreeAckWaitsIsReturnedToTheQueue() throws Exception {
        Message msg = mock(Message.class);
        var now = new AtomicLong(1_000);
        var progress = new AtomicLong(1_000);
        var keeper = AckKeeper.manual(msg, Duration.ofMillis(100), progress::get, now::get);

        now.set(1_300);
        keeper.tick();
        verify(msg, times(1)).inProgress();
        verify(msg, never()).nak();
        assertFalse(keeper.wedged(), "three ack waits idle is still alive");

        progress.set(1_300); // a phase change, a signal or a heartbeat
        now.set(1_550);
        keeper.tick();
        verify(msg, times(2)).inProgress();
        assertFalse(keeper.wedged(), "progress restarts the count");

        now.set(1_601);
        keeper.tick();
        verify(msg, times(1)).nak();
        assertTrue(keeper.wedged());
        assertTrue(keeper.stopped());

        now.set(5_000);
        keeper.tick();
        verify(msg, times(2)).inProgress();
        verify(msg, times(1)).nak();
    }

    @Test
    void aLateBeatBeforeAnyProgressIsNotWedgedUntilThreeAckWaitsFromTheStart() throws Exception {
        Message msg = mock(Message.class);
        var now = new AtomicLong(50_000);
        // The orchestrator last moved long ago, for an earlier request: the clock starts at this one.
        var keeper = AckKeeper.manual(msg, Duration.ofMillis(100), () -> 1L, now::get);
        now.set(50_200);
        keeper.tick();
        verify(msg, atLeast(1)).inProgress();
        verify(msg, never()).nak();
    }

    @Test
    void aFailedNakOfAWedgedRequestStillStopsTheKeeper() throws Exception {
        Message msg = mock(Message.class);
        doThrow(new IllegalStateException("connection closed")).when(msg).nak();
        var now = new AtomicLong(0);
        var keeper = AckKeeper.manual(msg, Duration.ofMillis(10), () -> 0L, now::get);
        now.set(1_000);
        assertDoesNotThrow(keeper::tick);
        assertTrue(keeper.wedged());
    }

    // close and the keeper's nak claim the request through one flag: a close that wins is never followed
    // by a nak.
    @Test
    void aTickAfterCloseNeverNaks() throws Exception {
        Message msg = mock(Message.class);
        var now = new AtomicLong(0);
        var keeper = AckKeeper.manual(msg, Duration.ofMillis(10), () -> 0L, now::get);
        keeper.close();
        now.set(1_000);

        keeper.tick();

        verify(msg, never()).nak();
        assertFalse(keeper.wedged(), "the closed request is its owner's");
    }

    // A tick already past its open check, reading progress, loses to a close that lands meanwhile: its
    // claim fails and it never naks.
    @Test
    void aTickPastItsCheckLosesToACloseThatLandsMeanwhile() throws Exception {
        Message msg = mock(Message.class);
        var inTick = new CountDownLatch(1);
        var release = new CountDownLatch(1);
        var now = new AtomicLong(1_000);
        var keeper = AckKeeper.manual(msg, Duration.ofMillis(10), () -> {
            inTick.countDown();
            try {
                assertTrue(release.await(DEADLINE_SECONDS, TimeUnit.SECONDS));
            } catch (InterruptedException e) {
                Thread.currentThread().interrupt();
            }
            return 0L;
        }, now::get);

        var ticker = new Thread(keeper::tick);
        ticker.start();
        assertTrue(inTick.await(DEADLINE_SECONDS, TimeUnit.SECONDS), "the tick is past its open check");
        keeper.close();
        release.countDown();
        ticker.join(TimeUnit.SECONDS.toMillis(DEADLINE_SECONDS));

        assertFalse(ticker.isAlive());
        verify(msg, never()).nak();
        assertFalse(keeper.wedged(), "the closed request is its owner's");
    }

    // A tick that already claimed the request holds close() until its nak and its local stop are done,
    // so whoever reads wedged() after close() reads the final answer.
    @Test
    void closeWaitsForATickThatIsReturningTheRequest() throws Exception {
        Message msg = mock(Message.class);
        var nakking = new CountDownLatch(1);
        var releaseNak = new CountDownLatch(1);
        doAnswer(inv -> {
            nakking.countDown();
            assertTrue(releaseNak.await(DEADLINE_SECONDS, TimeUnit.SECONDS));
            return null;
        }).when(msg).nak();
        var stopped = new CountDownLatch(1);
        var now = new AtomicLong(0);
        var keeper = AckKeeper.manual(msg, Duration.ofMillis(10), () -> 0L, now::get, stopped::countDown);
        now.set(1_000);

        var ticker = new Thread(keeper::tick);
        ticker.start();
        assertTrue(nakking.await(DEADLINE_SECONDS, TimeUnit.SECONDS), "the tick is returning the request");
        var closed = new CountDownLatch(1);
        var closer = new Thread(() -> {
            keeper.close();
            closed.countDown();
        });
        closer.start();
        assertFalse(closed.await(100, TimeUnit.MILLISECONDS), "close waits for the nak in progress");

        releaseNak.countDown();
        assertTrue(closed.await(DEADLINE_SECONDS, TimeUnit.SECONDS));
        assertTrue(keeper.wedged());
        assertTrue(stopped.await(DEADLINE_SECONDS, TimeUnit.SECONDS), "the local work was told to stop");
        ticker.join();
        closer.join();
    }
}
