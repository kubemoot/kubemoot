package ai.kubemoot.agent.modelserver;

import ai.kubemoot.agent.modelserver.QualityBlend.Evidence;
import com.fasterxml.jackson.databind.ObjectMapper;
import org.junit.jupiter.api.Test;

import java.util.List;
import java.util.Map;
import java.util.Optional;
import java.util.concurrent.atomic.AtomicInteger;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

/** The quality blend through the candidate policy: availability, builds, and the exploration draw. */
class CandidatePolicyQualityTest {

    private static final ObjectMapper MAPPER = new ObjectMapper();
    private static final String ESTABLISHED = "established";
    private static final String NEWCOMER = "newcomer";
    private static final String ESTABLISHED_BUILD = "hf:org/established@1";
    private static final String NEWCOMER_BUILD = "hf:org/newcomer@2";
    private static final String CANDIDATES =
            "[{\"model\":\"" + ESTABLISHED + "\",\"score\":100},{\"model\":\"" + NEWCOMER + "\",\"score\":90}]";

    private static ServerState server(boolean ready, String... models) {
        Map<String, ModelBuild> builds = Map.of(
                ESTABLISHED, new ModelBuild(ESTABLISHED_BUILD, null, null, null, null, null),
                NEWCOMER, new ModelBuild(NEWCOMER_BUILD, null, null, null, null, null));
        return new ServerState("s", "http://s", 1, 0, 0, List.of(models), ready, "t", 32_768, Map.of(), Map.of(),
                0L, Map.of(), Map.of(), "ollama", Map.of(), null, null, null, Map.of(), Map.of(), builds);
    }

    private static ModelQualityEvidence evidence(String work, long count, long right) {
        return new ModelQualityEvidence(() -> Map.of(
                ModelQualityEvidence.key(ESTABLISHED_BUILD, work), new Evidence(20, 18),
                ModelQualityEvidence.key(NEWCOMER_BUILD, work), new Evidence(count, right)), () -> 0L, Runnable::run);
    }

    private static CandidatePolicy policy(ModelQualityEvidence evidence, double exploreRate, AtomicInteger draws,
                                          double drawn) {
        return new CandidatePolicy(MAPPER, evidence,
                new CandidatePolicy.Rules(Optional.of(CANDIDATES), Optional.empty(), 10, 0, 0),
                new QualityBlend.Settings(10, exploreRate), () -> {
                    draws.incrementAndGet();
                    return drawn;
                });
    }

    private static CandidatePolicy.QualityContext ctx(String work, ServerState... states) {
        return new CandidatePolicy.QualityContext(work, List.of(states), true);
    }

    @Test
    void aPolicyWithoutAnEvidenceStoreLetsSizeDecide() {
        var policy = new CandidatePolicy(MAPPER, Optional.of(CANDIDATES), Optional.empty(), 10, 0, 0);
        var r = policy.mullingRanking(ESTABLISHED, m -> 0L, ctx("review", server(true, ESTABLISHED, NEWCOMER)));

        assertEquals(ESTABLISHED, r.preferred());
        assertTrue(r.reasons().isEmpty());
    }

    @Test
    void onlyModelsAReadyServerHostsAreCandidatesAndTheBuildComesFromTheServer() {
        var both = server(true, ESTABLISHED, NEWCOMER);
        assertTrue(CandidatePolicy.hosted(List.of(both), NEWCOMER));
        assertFalse(CandidatePolicy.hosted(List.of(server(false, NEWCOMER)), NEWCOMER), "a server that is not ready is absent");
        assertFalse(CandidatePolicy.hosted(List.of(server(true, ESTABLISHED)), NEWCOMER));
        assertEquals(Optional.of(NEWCOMER_BUILD), CandidatePolicy.buildOf(List.of(both), NEWCOMER));
        assertEquals(Optional.empty(), CandidatePolicy.buildOf(List.of(server(true, ESTABLISHED)), NEWCOMER));
    }

    @Test
    void measuredQualityMovesTheCallToTheBetterBuildAndAnAbsentBuildIsSkipped() {
        var draws = new AtomicInteger();
        // The established model is 18 of 20 right (90 on the size range of 100); the smaller
        // newcomer is 10 of 10 (100): measured quality outranks size.
        var policy = policy(evidence("review", 10, 10), 0.0, draws, 0.0);

        var both = policy.mullingRanking(ESTABLISHED, m -> 0L, ctx("review", server(true, ESTABLISHED, NEWCOMER)));
        assertEquals(NEWCOMER, both.preferred());
        assertEquals("review-measured+100 (n=10)", both.reasonFor(NEWCOMER));
        assertEquals("review-measured+90 (n=20)", both.reasonFor(ESTABLISHED));

        var newcomerGone = policy.mullingRanking(ESTABLISHED, m -> 0L, ctx("review", server(true, ESTABLISHED)));
        assertEquals(ESTABLISHED, newcomerGone.preferred(), "the best build is absent: the next best is used");
        assertEquals(List.of(ESTABLISHED), newcomerGone.acceptable());

        var returned = policy.mullingRanking(ESTABLISHED, m -> 0L, ctx("review", server(true, ESTABLISHED, NEWCOMER)));
        assertEquals(NEWCOMER, returned.preferred(), "its evidence applies the moment it is back");
        assertEquals(0, draws.get(), "review never takes the exploration draw");
    }

    @Test
    void theExplorationDrawIsTakenOnlyForGatherAndCalculateAtTheRate() {
        var draws = new AtomicInteger();
        var states = server(true, ESTABLISHED, NEWCOMER);

        var lucky = policy(evidence("gather", 1, 0), 0.05, draws, 0.04);
        var r = lucky.mullingRanking(ESTABLISHED, m -> 0L, ctx("gather", states));
        assertEquals(NEWCOMER, r.preferred());
        assertEquals("explore", r.reasonFor(NEWCOMER));
        assertEquals(1, draws.get());

        var unlucky = policy(evidence("gather", 1, 0), 0.05, draws, 0.05);
        assertEquals(ESTABLISHED, unlucky.mullingRanking(ESTABLISHED, m -> 0L, ctx("gather", states)).preferred(),
                "a draw at the rate is not below it");

        draws.set(0);
        for (String work : List.of("answer", "review", "triage")) {
            var always = policy(evidence(work, 1, 0), 1.0, draws, 0.0);
            var pick = always.mullingRanking(ESTABLISHED, m -> 0L, ctx(work, states));
            assertEquals(ESTABLISHED, pick.preferred(), work);
            assertFalse(pick.reasons().containsValue("explore"), work);
        }
        assertEquals(0, draws.get(), "work that is never explored does not take the draw");

        var placementOnly = new CandidatePolicy.QualityContext("gather", List.of(states), false);
        var notPlacing = policy(evidence("gather", 1, 0), 1.0, draws, 0.0)
                .mullingRanking(ESTABLISHED, m -> 0L, placementOnly);
        assertEquals(ESTABLISHED, notPlacing.preferred(), "a ranking that is not placing a call does not explore");
        assertEquals(0, draws.get());
    }

    @Test
    void aTriageRankingScoresTheTriageWork() {
        var policy = new CandidatePolicy(MAPPER, evidence("triage", 10, 10),
                new CandidatePolicy.Rules(Optional.empty(), Optional.of(CANDIDATES), 10, 0, 0), new QualityBlend.Settings(10, 0.0), () -> 0.0);
        var r = policy.triageRanking(ESTABLISHED, m -> 0L,
                new CandidatePolicy.QualityContext("triage", List.of(server(true, ESTABLISHED, NEWCOMER)), false));

        assertEquals("triage-measured+100 (n=10)", r.reasonFor(NEWCOMER));
    }
}
