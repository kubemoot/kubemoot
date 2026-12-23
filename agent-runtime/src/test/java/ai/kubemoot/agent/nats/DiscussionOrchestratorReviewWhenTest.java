package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.config.AgentProperties;
import org.junit.jupiter.api.Test;

import java.util.Optional;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.Mockito.when;

/**
 * The archetype's review.when: always (today), disagreement (only after a concern, block, failure or
 * differing verdicts) and never. A skipped review goes straight to synthesis and the reason is in the log.
 */
class DiscussionOrchestratorReviewWhenTest extends CoordinatorThreadTestBase {

    private static final String REVIEW_READY = "review_ready";
    private static final String AGREE = "agree";
    private static final String METRICS = "k8s-metrics";
    private static final String WORKLOADS = "k8s-workloads";
    private static final String ADVISOR = "k8s-advisor";
    private static final String NO_DISAGREEMENT = "no_disagreement";

    private volatile String reviewWhen = "";
    private final String resumes = """
            [{"name":"k8s-metrics","role":"tooler","domains":["kubernetes"]},
             {"name":"k8s-workloads","role":"tooler","domains":["kubernetes"]},
             {"name":"k8s-advisor","role":"analyst","domains":["kubernetes"]}]
            """;

    @Override
    protected boolean withBus() {
        return true;
    }

    @Override
    protected String resumesJson() {
        return resumes;
    }

    @Override
    protected void configureDiscuss(AgentProperties.Discuss discuss) {
        when(discuss.reviewConvene()).thenReturn(Optional.of("all"));
        when(discuss.reviewWhen()).thenReturn(reviewWhen.isEmpty() ? Optional.empty() : Optional.of(reviewWhen));
    }

    private void run(String when, String t, String metricsType, String workloadsType) throws Exception {
        reviewWhen = when;
        build(true);
        selection = SELECT_TWO;
        send(t, "human", "thread_start", "How many rows?", "{\"crew\":\"crew\",\"namespace\":\"ns\"}");
        advanceThroughAdvisory(t);
        send(t, METRICS, metricsType, "12 rows", null);
        send(t, WORKLOADS, workloadsType, "11 pods", null);
        settle(t, EVALUATION_TO_REVIEW);
    }

    private boolean reviewed() {
        return !publishedOfType(REVIEW_READY).isEmpty();
    }

    private boolean skippedFor(String reason) {
        return eventLog.events().stream().anyMatch(e -> reason.equals(e.data().path("reason").asText()));
    }

    private void closes(String t) throws Exception {
        await(() -> orchestrator.threadForTest(t).phase == DiscussionOrchestrator.Phase.CLOSED,
                "the thread did not close: " + timeline);
    }

    @Test
    void absent_reviewsAfterEveryEvaluation() throws Exception {
        run("", "a1", AGREE, AGREE);
        assertTrue(reviewed());
        assertFalse(skippedFor("review_off") || skippedFor(NO_DISAGREEMENT));
        assertEquals(null, orchestrator.threadForTest("a1").reviewSkipped, "absent adds nothing to the close");
        assertFalse(eventLog.events().stream().anyMatch(e -> e.data().has("reviewSkipped")));
    }

    @Test
    void always_reviewsEvenWhenEveryoneAgrees() throws Exception {
        run("always", "a2", AGREE, AGREE);
        assertTrue(reviewed());
    }

    @Test
    void never_skipsReviewAndSynthesizes() throws Exception {
        run("never", "n1", "concern", AGREE);
        assertFalse(reviewed(), "never skips even with a concern");
        assertTrue(skippedFor("review_off"));
        closes("n1");
        assertEquals("review_off", orchestrator.threadForTest("n1").reviewSkipped);
    }

    private String catalogWhen(String when, java.util.List<String> candidates) throws Exception {
        reviewWhen = when;
        build(true);
        return orchestrator.buildAdvisoryCatalog(resumes, candidates);
    }

    @Test
    void never_theCoordinatorIsNotOfferedAnalysts() throws Exception {
        for (var candidates : java.util.Arrays.asList(null, java.util.List.of(METRICS, WORKLOADS, ADVISOR))) {
            String catalog = catalogWhen("never", candidates);
            assertTrue(catalog.contains(METRICS) && catalog.contains(WORKLOADS), catalog);
            assertFalse(catalog.contains(ADVISOR), "an analyst has no turn without a review: " + catalog);
        }
    }

    /** Runs the selection step with a model that answers {@code answer} to every selection prompt. */
    private java.util.Set<String> selectedWhen(String when, String thread, String answer) throws Exception {
        reviewWhen = when;
        build(true);
        selection = answer;
        send(thread, "human", "thread_start", "How many rows?", "{\"crew\":\"crew\",\"namespace\":\"ns\"}");
        advanceThroughAdvisory(thread);
        return orchestrator.threadForTest(thread).innerCircle;
    }

    @Test
    void never_anAnalystTheCoordinatorNamesAnywayIsDropped() throws Exception {
        String both = "{\"selected\":[\"k8s-metrics\",\"k8s-advisor\"],\"brief\":\"Count the rows.\"}";
        assertEquals(java.util.Set.of(METRICS), selectedWhen("never", "s1", both));
        assertEquals(java.util.Set.of(METRICS, ADVISOR), selectedWhen("always", "s2", both));
    }

    @Test
    void never_theFallbackSelectionDropsAnalystsToo() throws Exception {
        String onlyAnAnalystThenBoth = "{\"selected\":[\"k8s-advisor\"],\"brief\":\"Check the rows.\","
                + "\"agents\":[{\"name\":\"k8s-advisor\",\"confidence\":0.9},{\"name\":\"k8s-metrics\",\"confidence\":0.8}],"
                + "\"overallConfidence\":0.9}";
        assertEquals(java.util.Set.of(METRICS), selectedWhen("never", "s3", onlyAnAnalystThenBoth));
    }

    @Test
    void aReviewThatCanRunKeepsAnalystsOnOffer() throws Exception {
        for (var when : java.util.List.of("", "always", "disagreement")) {
            assertTrue(catalogWhen(when, null).contains(ADVISOR), when);
            assertTrue(catalogWhen(when, java.util.List.of(ADVISOR)).contains(ADVISOR), when);
        }
    }

    @Test
    void disagreement_allAgreeSkipsReview() throws Exception {
        run("disagreement", "d1", AGREE, AGREE);
        assertFalse(reviewed());
        assertTrue(skippedFor(NO_DISAGREEMENT));
        closes("d1");
        assertEquals(NO_DISAGREEMENT, orchestrator.threadForTest("d1").reviewSkipped);
    }

    @Test
    void disagreement_aConcernRunsReview() throws Exception {
        run("disagreement", "d2", "concern", AGREE);
        assertTrue(reviewed());
        assertFalse(skippedFor(NO_DISAGREEMENT));
        assertEquals(java.util.Set.of(ADVISOR), orchestrator.threadForTest("d2").phaseRoster.get().members());
    }

    @Test
    void disagreement_aFailureRunsReview() throws Exception {
        run("disagreement", "d3", "failure", AGREE);
        assertTrue(reviewed());
    }

    @Test
    void disagreement_anInvalidValueFallsBackToAlways() throws Exception {
        run("sometimes", "i1", AGREE, AGREE);
        assertTrue(reviewed(), "an unknown value reviews always");
    }

    @Test
    void infrastructureFailureStillWinsOverReviewWhen() throws Exception {
        reviewWhen = "always";
        build(true);
        selection = SELECT_TWO;
        send("f1", "human", "thread_start", "How many rows?", "{\"crew\":\"crew\",\"namespace\":\"ns\"}");
        advanceThroughAdvisory("f1");
        var meta = "{\"failureType\":\"operator_unreachable\"}";
        send("f1", METRICS, "failure", "the operator is not reachable", meta);
        send("f1", WORKLOADS, "failure", "the operator is not reachable", meta);
        settle("f1", EVALUATION_TO_REVIEW);
        assertFalse(reviewed());
        assertTrue(skippedFor("infrastructure_failure"));
        closes("f1");
        assertEquals(null, orchestrator.threadForTest("f1").reviewSkipped, "an old skip reason is not recorded as reviewSkipped");
    }
}
