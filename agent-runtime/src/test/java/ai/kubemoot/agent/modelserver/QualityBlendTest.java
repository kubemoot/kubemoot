package ai.kubemoot.agent.modelserver;

import ai.kubemoot.agent.modelserver.QualityBlend.Evidence;
import com.fasterxml.jackson.databind.ObjectMapper;
import org.junit.jupiter.api.Test;

import java.util.HashMap;
import java.util.HashSet;
import java.util.List;
import java.util.Map;
import java.util.Optional;
import java.util.Set;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

/** Blending measured quality with the size score for one call. */
class QualityBlendTest {

    private static final ObjectMapper MAPPER = new ObjectMapper();
    private static final String LARGE = "qwen3:32b";
    private static final String MEDIUM = "qwen3.8:27b";
    private static final String SMALL = "qwen3:14b";
    private static final String LARGE_BUILD = "hf:Qwen/Qwen3-32B@a";
    private static final String MEDIUM_BUILD = "hf:Qwen/Qwen3.8-27B@b";
    private static final String SMALL_BUILD = "hf:Qwen/Qwen3-14B@c";
    private static final long MIN = 10;

    /** The reviewer's candidates from the card: size alone gives the large model the call. */
    private static final String REVIEWERS =
            "[{\"model\":\"" + LARGE + "\",\"score\":110},{\"model\":\"" + MEDIUM + "\",\"score\":100},"
                    + "{\"model\":\"" + SMALL + "\",\"score\":100}]";

    /** A world of servers and measurements: what is available, each model's build, the results. */
    private static final class World {
        final Set<String> available = new HashSet<>(List.of(LARGE, MEDIUM, SMALL));
        final Map<String, String> builds = Map.of(LARGE, LARGE_BUILD, MEDIUM, MEDIUM_BUILD, SMALL, SMALL_BUILD);
        final Map<String, Evidence> results = new HashMap<>();

        World result(String build, String work, long count, long right) {
            results.put(build + "|" + work, new Evidence(count, right));
            return this;
        }

        QualityBlend.Scoring scoring(String work, boolean explore) {
            return new QualityBlend.Scoring(work, available::contains, m -> Optional.ofNullable(builds.get(m)),
                    (b, w) -> Optional.ofNullable(results.get(b + "|" + w)), MIN, explore);
        }

        ModelCandidates.Ranking rank(String work, boolean explore) {
            return ModelCandidates.parse(Optional.of(REVIEWERS), MAPPER)
                    .rank(LARGE, 10, 0, m -> 0L, scoring(work, explore));
        }
    }

    @Test
    void withNoEvidenceSizeDecidesAndEveryModelSaysSo() {
        var r = new World().rank("review", false);

        assertEquals(LARGE, r.preferred());
        assertEquals("size+110 (no evidence)", r.reasonFor(LARGE));
        assertEquals("size+100 (no evidence)", r.reasonFor(MEDIUM));
        assertEquals(List.of(MEDIUM, SMALL), r.alternatives(), "the static tolerance alternatives, as before");
    }

    @Test
    void belowTheThresholdTheBlendMovesTowardTheMeasurementInProportion() {
        // large: 4 results, 1 right: measured 110*0.25 = 28 (rounded 27.5 -> 28); weight 0.4:
        // 0.6*110 + 0.4*28 = 77 (rounded 77.2).
        var world = new World().result(LARGE_BUILD, "review", 4, 1);
        var scored = QualityBlend.score(ModelCandidates.parse(Optional.of(REVIEWERS), MAPPER).ranked(),
                world.scoring("review", false));

        assertTrue(scored.active());
        assertEquals(77, scored.pool().get(0).score());
        assertEquals("review-blend+77 (n=4 of 10)", scored.reasons().get(LARGE));
        assertEquals("size+100 (no evidence)", scored.reasons().get(MEDIUM));
        assertEquals(MEDIUM, world.rank("review", false).preferred(), "the doubted large model drops below the medium one");
    }

    @Test
    void atTheThresholdMeasuredQualityReplacesSizeAndTheReasonSaysSo() {
        // The 2026-11-28 case: size says large, the measurements say the medium model reviews better.
        var world = new World()
                .result(LARGE_BUILD, "review", 12, 4)
                .result(MEDIUM_BUILD, "review", 10, 10);
        var r = world.rank("review", false);

        assertEquals(MEDIUM, r.preferred());
        assertEquals("review-measured+110 (n=10)", r.reasonFor(MEDIUM));
        assertEquals("review-measured+37 (n=12)", r.reasonFor(LARGE));
        assertFalse(r.alternatives().contains(LARGE), "37 is far outside the tolerance of 110");
    }

    @Test
    void evidenceIsPerKindOfWork() {
        var world = new World().result(LARGE_BUILD, "review", 20, 2).result(LARGE_BUILD, "gather", 20, 20);

        assertEquals(MEDIUM, world.rank("review", false).preferred());
        assertEquals(LARGE, world.rank("gather", false).preferred(), "good at gathering, bad at reviewing");
        assertEquals(LARGE, world.rank("answer", false).preferred(), "no evidence for answer: size decides");
    }

    @Test
    void whenTheBestBuildIsAbsentTheNextBestAvailableIsUsedAndItsEvidenceIsKept() {
        var world = new World()
                .result(MEDIUM_BUILD, "review", 12, 11)
                .result(SMALL_BUILD, "review", 12, 8)
                .result(LARGE_BUILD, "review", 12, 4);
        assertEquals(MEDIUM, world.rank("review", false).preferred());

        world.available.remove(MEDIUM);
        var next = world.rank("review", false);
        assertEquals(SMALL, next.preferred(), "the next best by the same evidence");
        assertFalse(next.acceptable().contains(MEDIUM), "an absent model is not a candidate");
        assertNoReasonFor(next, MEDIUM);

        world.available.add(MEDIUM);
        assertEquals(MEDIUM, world.rank("review", false).preferred(), "a returning build's evidence applies at once");
        assertEquals(new Evidence(12, 11), world.results.get(MEDIUM_BUILD + "|review"), "absence did not forget it");
    }

    private static void assertNoReasonFor(ModelCandidates.Ranking r, String model) {
        assertEquals("", r.reasonFor(model));
    }

    @Test
    void evidenceFollowsTheBuildNotTheModelName() {
        var world = new World().result("hf:someone-else/other@z", "review", 50, 50);
        assertEquals(LARGE, world.rank("review", false).preferred(), "evidence for another build changes nothing");
    }

    @Test
    void aModelWithNoBuildKeepsItsSizeScore() {
        var world = new World();
        var noBuilds = new QualityBlend.Scoring("review", world.available::contains, m -> Optional.empty(),
                (b, w) -> Optional.of(new Evidence(20, 0)), MIN, false);
        var r = ModelCandidates.parse(Optional.of(REVIEWERS), MAPPER).rank(LARGE, 10, 0, m -> 0L, noBuilds);

        assertEquals(LARGE, r.preferred());
        assertEquals("size+110 (no evidence)", r.reasonFor(LARGE));
    }

    @Test
    void explorationTriesTheBestModelWithTooLittleEvidenceOnlyForGatherAndCalculate() {
        // The medium and large builds are measured; the small one has two results.
        var world = new World()
                .result(LARGE_BUILD, "gather", 20, 19)
                .result(MEDIUM_BUILD, "gather", 20, 15)
                .result(SMALL_BUILD, "gather", 2, 1);

        var calm = world.rank("gather", false);
        assertEquals(LARGE, calm.preferred(), "no exploration draw: the measured best");

        var explored = world.rank("gather", true);
        assertEquals(SMALL, explored.preferred());
        assertEquals("explore", explored.reasonFor(SMALL));
        assertEquals(LARGE, explored.alternatives().get(0), "the measured best stays behind it as the fallback");
        assertFalse(explored.acceptable().contains(MEDIUM), "medium is outside the measured best's tolerance");

        for (String work : List.of("answer", "review", "triage")) {
            world.result(SMALL_BUILD, work, 2, 1).result(LARGE_BUILD, work, 20, 19);
            var r = world.rank(work, true);
            assertEquals(LARGE, r.preferred(), work + " never explores");
            assertFalse(r.reasons().containsValue("explore"), work);
        }
        var calculate = new World().result(LARGE_BUILD, "calculate", 20, 19).result(SMALL_BUILD, "calculate", 1, 0);
        assertEquals(MEDIUM, calculate.rank("calculate", true).preferred(),
                "the best-scored build with too little evidence: the unmeasured medium model (100) over the thin small one (90)");
    }

    @Test
    void explorationNeedsABuildWithTooLittleEvidenceThatIsNotAlreadyThePick() {
        var allMeasured = new World()
                .result(LARGE_BUILD, "gather", 20, 19).result(MEDIUM_BUILD, "gather", 20, 15).result(SMALL_BUILD, "gather", 20, 3);
        assertEquals(LARGE, allMeasured.rank("gather", true).preferred(), "every build has enough evidence");

        var onlyTheBestIsThin = new World().result(LARGE_BUILD, "gather", 3, 3)
                .result(MEDIUM_BUILD, "gather", 20, 3).result(SMALL_BUILD, "gather", 20, 3);
        var r = onlyTheBestIsThin.rank("gather", true);
        assertFalse(r.reasons().containsValue("explore"), "the best-scored thin build is already the pick");
    }

    @Test
    void explorationFiresAtColdStartWhenNoBuildHasAnyEvidence() {
        var world = new World();

        var calm = world.rank("gather", false);
        assertEquals(LARGE, calm.preferred());
        assertEquals("size+110 (no evidence)", calm.reasonFor(LARGE));

        var explored = world.rank("gather", true);
        assertEquals(MEDIUM, explored.preferred(), "the best-scored other build: the first at 100, in list order");
        assertEquals("explore", explored.reasonFor(MEDIUM));
        assertEquals(LARGE, explored.alternatives().get(0), "the size pick stays behind it as the fallback");

        assertEquals(LARGE, world.rank("review", true).preferred(), "review never explores, even cold");
        assertEquals(LARGE, world.rank("answer", true).preferred(), "answer never explores, even cold");
    }

    @Test
    void coldStartExplorationOnlyTriesAvailableBuilds() {
        var world = new World();
        world.available.remove(MEDIUM);
        world.available.remove(SMALL);
        assertEquals(LARGE, world.rank("gather", true).preferred(), "nothing else is available to try");
    }

    @Test
    void settingsAreClamped() {
        assertEquals(1, new QualityBlend.Settings(0, 0.5).minResults());
        assertEquals(1.0, new QualityBlend.Settings(5, 7).exploreRate());
        assertEquals(0.0, new QualityBlend.Settings(5, -1).exploreRate());
        assertEquals(0.0, new QualityBlend.Settings(5, Double.NaN).exploreRate());
    }
}
