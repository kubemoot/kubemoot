package ai.kubemoot.agent.modelserver;

import ai.kubemoot.agent.modelserver.QualityBlend.Evidence;
import com.fasterxml.jackson.databind.ObjectMapper;
import org.junit.jupiter.api.Test;

import java.util.HashMap;
import java.util.List;
import java.util.Map;
import java.util.Optional;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertNotEquals;
import static org.junit.jupiter.api.Assertions.assertNull;
import static org.junit.jupiter.api.Assertions.assertTrue;

/**
 * Speed never chooses between size classes on a guess: the overnight case (every agent on the
 * 14b on an idle server while the 32b and the 27b went unused) and the rules around it.
 */
class SizeClassGuardTest {

    private static final ObjectMapper MAPPER = new ObjectMapper();
    private static final String LARGE = "qwen3:32b";
    private static final String MEDIUM = "qwen3.8:27b";
    private static final String MID14 = "qwen3:14b";
    private static final long MIN = 10;

    /** The overnight list: the 32b is large, the 27b and the 14b medium, the scores 10 apart. */
    private static final String OVERNIGHT = "["
            + "{\"model\":\"" + LARGE + "\",\"score\":110,\"size\":\"large\"},"
            + "{\"model\":\"" + MEDIUM + "\",\"score\":100,\"size\":\"medium\"},"
            + "{\"model\":\"" + MID14 + "\",\"score\":100,\"size\":\"medium\"}]";

    /** The 14b leads on score (gather prefers a small model), the 32b within the margin. */
    private static final String SMALL_LEADS = "["
            + "{\"model\":\"" + MID14 + "\",\"score\":105,\"size\":\"small\"},"
            + "{\"model\":\"" + LARGE + "\",\"score\":100,\"size\":\"large\"}]";

    /** The 32b and the 14b alone, the scores 10 apart. */
    private static final String PAIR = "["
            + "{\"model\":\"" + LARGE + "\",\"score\":110,\"size\":\"large\"},"
            + "{\"model\":\"" + MID14 + "\",\"score\":100,\"size\":\"medium\"}]";

    private final Map<String, Evidence> results = new HashMap<>();

    private SizeClassGuardTest result(String model, long count, long right) {
        results.put(model, new Evidence(count, right));
        return this;
    }

    private QualityBlend.Scoring scoring(String work, boolean explore) {
        return new QualityBlend.Scoring(work, m -> true, Optional::of,
                (build, w) -> Optional.ofNullable(results.get(build)), MIN, explore);
    }

    private ModelCandidates.Ranking rank(String json, String bound, String work) {
        return ModelCandidates.parse(Optional.of(json), MAPPER).rank(bound, 10, 0, m -> 0L, scoring(work, false));
    }

    @Test
    void theOvernightCaseWithNoEvidencePlacesOnTheLargerClassOnly() {
        for (String work : List.of(AgentWork.ANSWER, AgentWork.FACT_CHECK, AgentWork.GATHER, AgentWork.CALCULATE)) {
            var r = rank(OVERNIGHT, LARGE, work);

            assertEquals(LARGE, r.preferred(), work);
            assertTrue(r.alternatives().isEmpty(), work + ": the 14b and the 27b are another class, not within the margin");
            assertEquals(List.of(LARGE), r.acceptable(), work);
        }
    }

    @Test
    void theLargerClassWinsEvenWhenTheSmallerScoresHigherWithNoEvidence() {
        var r = rank(SMALL_LEADS, MID14, AgentWork.GATHER);

        assertEquals(LARGE, r.preferred());
        assertTrue(r.alternatives().isEmpty());
    }

    @Test
    void modelsOfTheSameClassStayWithinTheMarginSoSpeedChoosesAmongThem() {
        var json = "[{\"model\":\"" + MEDIUM + "\",\"score\":100,\"size\":\"medium\"},"
                + "{\"model\":\"" + MID14 + "\",\"score\":95,\"size\":\"medium\"},"
                + "{\"model\":\"small:8b\",\"score\":95,\"size\":\"small\"}]";
        var r = rank(json, MEDIUM, AgentWork.GATHER);

        assertEquals(MEDIUM, r.preferred());
        assertEquals(List.of(MID14), r.alternatives(), "the same class stays, the smaller class is dropped");
    }

    @Test
    void theGuardAppliesWithoutAScoringContextToo() {
        var r = ModelCandidates.parse(Optional.of(OVERNIGHT), MAPPER).rank(LARGE, 10, 0, m -> 0L);

        assertEquals(LARGE, r.preferred());
        assertTrue(r.alternatives().isEmpty());
    }

    @Test
    void factCheckAndAnswerNeverTakeASmallerClassOnSpeedEvenWithPartialEvidence() {
        // The 14b has 4 of 10 results, all right: the blend rates it far above the 32b, below minResults.
        result(MID14, 4, 4);
        for (String work : List.of(AgentWork.FACT_CHECK, AgentWork.ANSWER)) {
            var r = rank(OVERNIGHT, MID14, work);

            assertEquals(LARGE, r.preferred(), work);
            assertFalse(r.acceptable().contains(MID14), work);
        }
    }

    @Test
    void factCheckPlacesOnTheLargestClassWhenTheRankingHeldNoneOfIt() {
        // The bound model is the 14b and the 32b is far outside the margin.
        var json = "[{\"model\":\"" + MID14 + "\",\"score\":90,\"size\":\"medium\"},"
                + "{\"model\":\"" + LARGE + "\",\"score\":40,\"size\":\"large\"}]";
        var r = rank(json, MID14, AgentWork.FACT_CHECK);

        assertEquals(LARGE, r.preferred());
        assertTrue(r.alternatives().isEmpty());
    }

    @Test
    void measuredQualityLetsASmallerClassTakeFactCheckWhenAtLeastAsGoodWithEnoughResults() {
        result(MID14, MIN, MIN);
        result(LARGE, MIN, 8);
        var r = rank(OVERNIGHT, LARGE, AgentWork.FACT_CHECK);

        assertTrue(r.acceptable().contains(MID14), "measured at least as good with minResults: it may be used");
        assertEquals(MID14, r.preferred());
    }

    @Test
    void aSmallerClassMeasuredWorseOrLessThanMinResultsDoesNotQualifyForFactCheck() {
        result(MID14, MIN, 5);
        result(LARGE, MIN, 8);
        assertFalse(rank(OVERNIGHT, LARGE, AgentWork.FACT_CHECK).acceptable().contains(MID14), "worse");

        results.clear();
        result(MID14, MIN - 1, MIN - 1);
        result(LARGE, MIN, 8);
        assertFalse(rank(OVERNIGHT, LARGE, AgentWork.FACT_CHECK).acceptable().contains(MID14), "too few results");

        results.clear();
        result(MID14, MIN, MIN);
        assertFalse(rank(OVERNIGHT, LARGE, AgentWork.FACT_CHECK).acceptable().contains(MID14),
                "nothing measured for the larger class to compare with");
    }

    @Test
    void measuredEqualEvidenceKeepsTheMarginSoTheFasterOfTheTwoCanWin() {
        result(LARGE, MIN, 8);
        result(MID14, MIN, 8);
        var r = rank(PAIR, LARGE, AgentWork.GATHER);

        assertEquals(LARGE, r.preferred());
        assertTrue(r.alternatives().contains(MID14), "both well measured: within the margin, placement may pick the faster");
    }

    @Test
    void evidenceBelowMinResultsOnOneSideDoesNotKeepTheMargin() {
        result(LARGE, MIN, 8);
        result(MID14, MIN - 1, MIN - 2);
        var r = rank(PAIR, LARGE, AgentWork.GATHER);

        assertEquals(LARGE, r.preferred(), "the blend puts the 14b within the margin, but it has too few results");
        assertFalse(r.acceptable().contains(MID14));
    }

    @Test
    void modelsOfNoKnownSizeAreLeftAsTheyWere() {
        var json = "[{\"model\":\"a\",\"score\":100},{\"model\":\"b\",\"score\":95}]";
        var r = rank(json, "a", AgentWork.ANSWER);

        assertEquals("a", r.preferred());
        assertEquals(List.of("b"), r.alternatives());
    }

    @Test
    void explorationStaysLimitedToGatherAndCalculate() {
        for (String work : List.of(AgentWork.FACT_CHECK, AgentWork.ANSWER)) {
            var pool = ModelCandidates.parse(Optional.of(OVERNIGHT), MAPPER).ranked();
            assertNull(QualityBlend.exploreTarget(pool, scoring(work, true), LARGE), work + " is never explored");
            assertEquals(LARGE, ModelCandidates.parse(Optional.of(OVERNIGHT), MAPPER)
                    .rank(LARGE, 10, 0, m -> 0L, scoring(work, true)).preferred(), work);
        }
        var pool = ModelCandidates.parse(Optional.of(OVERNIGHT), MAPPER).ranked();
        for (String work : List.of(AgentWork.GATHER, AgentWork.CALCULATE)) {
            assertNotEquals(null, QualityBlend.exploreTarget(pool, scoring(work, true), LARGE), work + " may be explored");
        }
    }
}
