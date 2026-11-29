package ai.kubemoot.agent.util;

import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.Timeout;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

class StopwatchTest {

    @Test
    void aFreshStopwatchHasNotElapsedANegativeTime() {
        var watch = Stopwatch.start();
        assertTrue(watch.elapsedMs() >= 0L);
    }

    @Test
    @Timeout(10)
    void elapsedTimeOnlyGrowsAndPassedFollowsIt() {
        var watch = Stopwatch.start();
        assertFalse(watch.passed(60_000L));
        long previous = 0L;
        while (watch.elapsedMs() < 5L) {
            long now = watch.elapsedMs();
            assertTrue(now >= previous, "elapsed went from " + previous + " to " + now);
            previous = now;
            Thread.onSpinWait();
        }
        assertTrue(watch.passed(5L));
        assertTrue(watch.passed(0L));
    }

    @Test
    void theStartIsTheWallClockTimeOfTheCall() {
        long before = System.currentTimeMillis();
        long started = Stopwatch.start().startedAtMs();
        long after = System.currentTimeMillis();
        assertTrue(started >= before && started <= after, "started at " + started);
        assertEquals(started, Stopwatch.start().startedAtMs(), 1_000L);
    }

    @Test
    @Timeout(10)
    void monotonicNowNeverMovesBackAndStartsNearTheWallClock() {
        var first = Stopwatch.monotonicNow();
        assertTrue(Math.abs(first.toEpochMilli() - System.currentTimeMillis()) < 60_000L);
        var previous = first;
        long startMs = Stopwatch.monotonicMs();
        while (Stopwatch.monotonicMs() - startMs < 3L) {
            var now = Stopwatch.monotonicNow();
            assertFalse(now.isBefore(previous));
            previous = now;
            Thread.onSpinWait();
        }
        assertTrue(Stopwatch.monotonicNow().isAfter(first));
    }
}
