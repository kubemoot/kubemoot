package ai.kubemoot.placement;

import com.fasterxml.jackson.databind.ObjectMapper;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Tag;
import org.junit.jupiter.api.Test;

import java.io.IOException;
import java.util.ArrayList;
import java.util.List;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.Future;
import java.util.concurrent.TimeUnit;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;

/** The Moot budget meter: the window, both dimensions, unmetered namespaces and the compare-and-set. */
@Tag("short")
class MootBudgetLedgerTest {

    private static final String NS = "crew-ns";
    private static final long HOUR = 3_600_000L;
    private static final long T0 = 1_000_000_000L;

    private InMemoryBudgetStore store;
    private MootBudgetLedger ledger;

    @BeforeEach
    void setUp() {
        store = new InMemoryBudgetStore();
        ledger = new MootBudgetLedger(store, new ObjectMapper());
    }

    private void limits(long windowMs, long tokens, long acceleratorMs) {
        store.putLimits(NS, "{\"windowMs\":" + windowMs + ",\"tokens\":" + tokens + ",\"acceleratorMs\":"
                + acceleratorMs + "}");
    }

    @Test
    void aNamespaceWithNoLimitsIsUnmetered_nothingIsCountedOrRefused() throws IOException {
        ledger.record(NS, 1_000_000, 1_000_000, T0);

        assertTrue(ledger.exhausted(NS, T0).isEmpty());
        assertEquals(null, store.text(NS + ".used"), "an unmetered namespace is not written");
    }

    @Test
    void useBelowTheLimitIsAllowed_andReachingItRefusesWithTheFigures() throws IOException {
        limits(HOUR, 1_000, 0);

        ledger.record(NS, 999, 5, T0);
        assertTrue(ledger.exhausted(NS, T0 + 1).isEmpty());

        ledger.record(NS, 1, 5, T0 + 2);
        var refused = ledger.exhausted(NS, T0 + 3).orElseThrow();
        assertEquals(MootBudgetLedger.DIMENSION_TOKENS, refused.dimension());
        assertEquals(1_000, refused.used());
        assertEquals(1_000, refused.limit());
        assertEquals(T0 + HOUR, refused.resetsAtMs(), "the window runs from its first call");
    }

    @Test
    void theWindowResetsExactlyAtItsEnd() throws IOException {
        limits(HOUR, 10, 0);
        ledger.record(NS, 10, 0, T0);

        assertTrue(ledger.exhausted(NS, T0 + HOUR - 1).isPresent());
        assertTrue(ledger.exhausted(NS, T0 + HOUR).isEmpty(), "at the end the window is over");

        ledger.record(NS, 3, 0, T0 + HOUR + 5);
        assertTrue(ledger.exhausted(NS, T0 + HOUR + 6).isEmpty());
        assertTrue(store.text(NS + ".used").contains("\"windowStart\":" + (T0 + HOUR + 5)),
                "the next window starts at the first call after the end");
        assertTrue(store.text(NS + ".used").contains("\"tokens\":3"));
    }

    @Test
    void theAcceleratorDimensionIsCountedInSecondsAndRefusesOnItsOwn() throws IOException {
        limits(HOUR, 0, 10_000);

        ledger.record(NS, 5_000_000, 9_999, T0);
        assertTrue(ledger.exhausted(NS, T0 + 1).isEmpty(), "tokens are not limited here");

        ledger.record(NS, 0, 1, T0 + 2);
        var refused = ledger.exhausted(NS, T0 + 3).orElseThrow();
        assertEquals(MootBudgetLedger.DIMENSION_ACCELERATOR, refused.dimension());
        assertEquals(10, refused.used());
        assertEquals(10, refused.limit());
    }

    @Test
    void whenBothDimensionsAreLimited_theOneThatRanOutIsNamed() throws IOException {
        limits(HOUR, 100, 10_000);
        ledger.record(NS, 100, 20_000, T0);

        assertEquals(MootBudgetLedger.DIMENSION_TOKENS, ledger.exhausted(NS, T0 + 1).orElseThrow().dimension());
    }

    @Test
    void aCallThatReportsNothingAddsNothing() throws IOException {
        limits(HOUR, 100, 0);

        ledger.record(NS, 0, 0, T0);
        ledger.record(NS, -5, -5, T0);

        assertEquals(null, store.text(NS + ".used"));
    }

    @Test
    void aLimitLoweredBelowTheUseRefusesAtOnce_withoutResettingTheWindow() throws IOException {
        limits(HOUR, 1_000, 0);
        ledger.record(NS, 600, 0, T0);
        assertTrue(ledger.exhausted(NS, T0 + 1).isEmpty());

        limits(HOUR, 500, 0);

        var refused = ledger.exhausted(NS, T0 + 2).orElseThrow();
        assertEquals(600, refused.used());
        assertEquals(500, refused.limit());
        assertEquals(T0 + HOUR, refused.resetsAtMs(), "the window is unchanged");
    }

    @Test
    void deletingTheLimitsMakesTheNamespaceUnmetered_andUseIsNotCountedAgain() throws IOException {
        limits(HOUR, 10, 0);
        ledger.record(NS, 10, 0, T0);
        store.remove(NS + ".limits");

        assertTrue(ledger.exhausted(NS, T0 + 1).isEmpty());
        ledger.record(NS, 50, 0, T0 + 2);
        assertTrue(store.text(NS + ".used").contains("\"tokens\":10"));
    }

    @Test
    void limitsThatNameNoNumberOrCannotBeReadMeterNothing() throws IOException {
        store.putLimits(NS, "{\"windowMs\":3600000}");
        ledger.record(NS, 99, 99, T0);
        assertEquals(null, store.text(NS + ".used"));

        store.putLimits(NS, "not json");
        assertTrue(ledger.exhausted(NS, T0).isEmpty());
    }

    @Test
    void aLostCompareAndSetIsRetriedAgainstTheNewerValue_soNeitherCountIsLost() throws IOException {
        limits(HOUR, 1_000, 0);
        ledger.record(NS, 100, 0, T0);
        store.rivalBeforeNextWrite(() -> store.foreignUsed(NS, "{\"windowStart\":" + T0
                + ",\"tokens\":150,\"acceleratorMs\":0}"));

        ledger.record(NS, 10, 0, T0 + 1);

        assertEquals(1, store.conflicts.get());
        assertTrue(store.text(NS + ".used").contains("\"tokens\":160"), store.text(NS + ".used"));
    }

    @Test
    void aFirstWriteLostToARivalCreateIsRetriedAsAnUpdate() throws IOException {
        limits(HOUR, 1_000, 0);
        store.rivalBeforeNextWrite(() -> store.foreignUsed(NS, "{\"windowStart\":" + T0
                + ",\"tokens\":40,\"acceleratorMs\":0}"));

        ledger.record(NS, 2, 0, T0);

        assertTrue(store.text(NS + ".used").contains("\"tokens\":42"), store.text(NS + ".used"));
    }

    @Test
    void anUnreadableBucketIsAnErrorTheCallerHandles() {
        limits(HOUR, 10, 0);
        store.fail();

        assertThrows(IOException.class, () -> ledger.exhausted(NS, T0));
        assertThrows(IOException.class, () -> ledger.record(NS, 1, 0, T0));
    }

    @Test
    void concurrentCallersLoseNoCount() throws Exception {
        limits(HOUR, 1_000_000, 0);
        int callers = 16;
        int callsEach = 50;
        ExecutorService pool = Executors.newFixedThreadPool(callers);
        CountDownLatch go = new CountDownLatch(1);
        List<Future<?>> done = new ArrayList<>();
        for (int c = 0; c < callers; c++) {
            done.add(pool.submit(() -> {
                go.await();
                for (int i = 0; i < callsEach; i++) {
                    ledger.record(NS, 1, 0, T0);
                }
                return null;
            }));
        }
        go.countDown();
        for (Future<?> f : done) {
            f.get(60, TimeUnit.SECONDS);
        }
        pool.shutdownNow();

        assertTrue(store.text(NS + ".used").contains("\"tokens\":" + callers * callsEach), store.text(NS + ".used"));
        assertFalse(ledger.exhausted(NS, T0).isPresent());
    }
}
