package ai.kubemoot.agent.modelserver;

import ai.kubemoot.agent.modelserver.QualityBlend.Evidence;
import com.fasterxml.jackson.databind.ObjectMapper;
import org.junit.jupiter.api.Test;

import java.util.HashMap;
import java.util.Map;
import java.util.concurrent.atomic.AtomicInteger;
import java.util.concurrent.atomic.AtomicLong;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;

/** The cached view of the kubemoot_model_quality bucket. */
class ModelQualityEvidenceTest {

    private static final String BUILD = "hf:Qwen/Qwen3.8-27B@abc#awq";
    private static final String KEY = "hf_3aQwen_2fQwen3_2e8-27B_40abc_23awq.fact-check";

    @Test
    void theKeyIsTheEscapedBuildIdAndTheKindOfWork() {
        assertEquals(KEY, ModelQualityEvidence.key(BUILD, "fact-check"), "the fitness runner writes this key");
    }

    @Test
    void evidenceKeptUnderTheOldWordForFactCheckIsNotRead() {
        var oldKey = "hf_3aQwen_2fQwen3_2e8-27B_40abc_23awq.review";
        var evidence = new ModelQualityEvidence(() -> Map.of(oldKey, new Evidence(12, 12)), () -> 0L, Runnable::run);
        evidence.of(BUILD, "fact-check");
        assertTrue(evidence.of(BUILD, "fact-check").isEmpty(),
                "an entry keyed review was measured by another rule of rightness and is left unused");
    }

    @Test
    void aSnapshotAnswersWithoutReadingPerCallAndRefreshesAfterTheInterval() {
        var reads = new AtomicInteger();
        var now = new AtomicLong(1_000_000L);
        var bucket = new java.util.concurrent.atomic.AtomicReference<Map<String, Evidence>>(Map.of(KEY, new Evidence(12, 9)));
        var evidence = new ModelQualityEvidence(() -> {
            reads.incrementAndGet();
            return bucket.get();
        }, now::get, Runnable::run);

        evidence.of(BUILD, "fact-check");
        assertEquals(new Evidence(12, 9), evidence.of(BUILD, "fact-check").orElseThrow());
        assertEquals(1, reads.get(), "many calls inside the interval read the bucket once");

        bucket.set(Map.of(KEY, new Evidence(13, 9)));
        now.addAndGet(ModelQualityEvidence.REFRESH_MS - 1);
        assertEquals(12, evidence.of(BUILD, "fact-check").orElseThrow().count());
        now.addAndGet(1);
        evidence.of(BUILD, "fact-check");
        assertEquals(13, evidence.of(BUILD, "fact-check").orElseThrow().count(), "the next read is picked up");
        assertEquals(2, reads.get());
    }

    @Test
    void aFailedReadKeepsWhatWasKnown() {
        var now = new AtomicLong(0L);
        var fail = new boolean[] {false};
        var evidence = new ModelQualityEvidence(() -> {
            if (fail[0]) {
                throw new IllegalStateException("NATS is down");
            }
            return Map.of(KEY, new Evidence(10, 5));
        }, now::get, Runnable::run);
        evidence.of(BUILD, "fact-check");

        fail[0] = true;
        now.addAndGet(ModelQualityEvidence.REFRESH_MS);
        assertEquals(new Evidence(10, 5), evidence.of(BUILD, "fact-check").orElseThrow(),
                "a build keeps its evidence while the bucket cannot be read");
        now.addAndGet(ModelQualityEvidence.REFRESH_MS);
        fail[0] = false;
        assertTrue(evidence.of(BUILD, "fact-check").isPresent());
    }

    @Test
    void beforeTheFirstReadFinishesThereIsNoEvidence() {
        var queued = new java.util.ArrayList<Runnable>();
        var evidence = new ModelQualityEvidence(() -> Map.of(KEY, new Evidence(10, 5)), () -> 0L, queued::add);

        assertTrue(evidence.of(BUILD, "fact-check").isEmpty(), "the call is not held for the read");
        queued.forEach(Runnable::run);
        assertTrue(evidence.of(BUILD, "fact-check").isPresent());
        assertTrue(evidence.of(BUILD, "gather").isEmpty(), "another kind of work has none");
        assertTrue(evidence.of("hf:other@x", "fact-check").isEmpty(), "another build has none");
    }

    @Test
    void parseKeepsOnlyPossibleCounts() throws Exception {
        Map<String, Evidence> out = new HashMap<>();
        var mapper = new ObjectMapper();
        ModelQualityEvidence.parse("a", mapper.readTree("{\"count\":12,\"right\":9}"), out);
        ModelQualityEvidence.parse("none", mapper.readTree("{\"count\":0,\"right\":0}"), out);
        ModelQualityEvidence.parse("more-right-than-count", mapper.readTree("{\"count\":3,\"right\":4}"), out);
        ModelQualityEvidence.parse("negative", mapper.readTree("{\"count\":3,\"right\":-1}"), out);
        ModelQualityEvidence.parse("bare", mapper.readTree("{}"), out);

        assertEquals(Map.of("a", new Evidence(12, 9)), out);
    }

    @Test
    void concurrentReadersAndRefreshesAlwaysSeeACompleteSnapshot() throws Exception {
        var now = new AtomicLong(0L);
        var generation = new AtomicInteger();
        var evidence = new ModelQualityEvidence(
                () -> Map.of(KEY, new Evidence(generation.incrementAndGet(), 1)), now::get, Runnable::run);
        var pool = java.util.concurrent.Executors.newFixedThreadPool(8);
        try {
            var failures = new AtomicInteger();
            var tasks = new java.util.ArrayList<java.util.concurrent.Future<?>>();
            for (int t = 0; t < 8; t++) {
                tasks.add(pool.submit(() -> {
                    for (int i = 0; i < 500; i++) {
                        now.addAndGet(ModelQualityEvidence.REFRESH_MS);
                        var seen = evidence.of(BUILD, "fact-check");
                        if (seen.isPresent() && seen.get().right() != 1) {
                            failures.incrementAndGet();
                        }
                    }
                }));
            }
            for (var task : tasks) {
                task.get(30, java.util.concurrent.TimeUnit.SECONDS);
            }
            assertEquals(0, failures.get(), "no reader saw a torn or foreign snapshot");
            assertTrue(evidence.of(BUILD, "fact-check").isPresent(), "a snapshot is published after the refreshes");
            assertTrue(generation.get() > 1, "refreshes ran while readers were active");
        } finally {
            pool.shutdownNow();
        }
    }

    @Test
    void anAgentHasNoSourceOfEvidenceAndNeverReadsTheClusterBucket() {
        var evidence = new ModelQualityEvidence();

        assertTrue(evidence.of("any-build", "tooling").isEmpty(), "no source, no evidence");
        assertTrue(evidence.of("any-build", "tooling").isEmpty(), "and a second ask is the same");
    }
}
