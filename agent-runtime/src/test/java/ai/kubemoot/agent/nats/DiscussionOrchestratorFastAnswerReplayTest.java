package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.config.AgentProperties;
import org.junit.jupiter.api.Test;
import org.mockito.ArgumentCaptor;

import java.util.List;
import java.util.Optional;
import java.util.Set;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.Mockito.atLeastOnce;
import static org.mockito.Mockito.verify;
import static org.mockito.Mockito.when;

/**
 * Replays the event sequence of the 2026-11-29 smoke thread on a crew shaped like the Pilot (domain
 * convening, the generalists first, a calculating analyst that declares no domain) and asserts who is
 * convened to review and when a simple answer finishes after evaluation. The thread took over eight
 * minutes: the review convened the calculator, whose turn ran to its deadline, then a second pass.
 */
class DiscussionOrchestratorFastAnswerReplayTest extends CoordinatorThreadTestBase {

    private static final String T = "t-smoke";
    private static final String START_META = "{\"crew\":\"crew\",\"namespace\":\"ns\"}";
    private static final String PVE = "proxmox-pve";
    private static final String PROXMOX_ADVISOR = "proxmox-advisor";
    private static final String K8S_ADVISOR = "k8s-advisor";

    @Override
    protected String resumesJson() {
        return """
                [{"name":"proxmox-pve","role":"tooler","domains":["proxmox"],"tools":["proxmox_nodes"]},
                 {"name":"k8s-services","role":"tooler","domains":["kubernetes"],"tools":["resources_list"]},
                 {"name":"docs-search","role":"tooler","tools":["search"]},
                 {"name":"proxmox-advisor","role":"analyst","domains":["proxmox"]},
                 {"name":"k8s-advisor","role":"analyst","domains":["kubernetes"]},
                 {"name":"compute","role":"analyst","work":"calculate",
                  "tools":["execute_code","validate_code","workspace_head"]}]
                """;
    }

    @Override
    protected void configureDiscuss(AgentProperties.Discuss discuss) {
        when(discuss.reviewConvene()).thenReturn(Optional.of("domain"));
        when(discuss.reviewFallback()).thenReturn(Optional.of("primary"));
        when(discuss.reviewGeneralists()).thenReturn(Optional.empty());
        when(discuss.reviewOrder()).thenReturn(Optional.of("generalistsFirst"));
    }

    @Override
    protected boolean withBus() {
        return true;
    }

    private void start(String selectionJson) throws Exception {
        start(selectionJson, "Describe the proxmox nodes.");
    }

    private void start(String selectionJson, String question) throws Exception {
        selection = selectionJson;
        send(T, "human", "thread_start", question, START_META);
        advanceThroughAdvisory(T);
    }

    private List<String> reviewRosters() {
        return eventLog.events().stream().filter(e -> "review_started".equals(e.type()))
                .map(e -> {
                    var names = new java.util.ArrayList<String>();
                    e.data().path("roster").forEach(n -> names.add(n.asText()));
                    return names.stream().sorted().toList().toString();
                }).toList();
    }

    private boolean skippedReview() {
        return eventLog.events().stream().anyMatch(e -> "skip_review".equals(e.data().path("reason").asText()));
    }

    @Test
    void theSmokeThread_convenesTheDomainAdvisorsInOnePassAndNotTheCalculator() throws Exception {
        start("{\"selected\":[\"k8s-services\",\"proxmox-pve\"],\"brief\":\"Read both.\","
                + "\"technologies\":[\"k8s\",\"proxmox\"]}");
        send(T, "k8s-services", "failure", "the read failed", null);
        send(T, PVE, "agree", "Three nodes: pve1, pve2, pve3.", null);
        settle(T, EVALUATION_TO_REVIEW);
        awaitTypes(T, 1, "review_started");

        assertEquals(List.of("[" + K8S_ADVISOR + ", " + PROXMOX_ADVISOR + "]"), reviewRosters(),
                "one pass, both advisors whose domain the findings touch, no calculator and no second pass");
        assertEquals(Set.of(K8S_ADVISOR, PROXMOX_ADVISOR),
                Set.copyOf(orchestrator.threadForTest(T).phaseRoster.get().members()));
    }

    @Test
    void aFindingThatHoldsACalculation_bringsTheCalculatorIntoTheReview() throws Exception {
        start("{\"selected\":[\"proxmox-pve\"],\"brief\":\"Read.\",\"technologies\":[\"proxmox\"]}");
        send(T, PVE, "agree", "Total 96 GiB.\n[CALL key=a/001-execute_code tool=execute_code args=sum]", null);
        settle(T, EVALUATION_TO_REVIEW);
        awaitTypes(T, 1, "review_started");

        assertEquals(List.of("[compute]"), reviewRosters().subList(0, 1), "the calculator reviews first");
    }

    @Test
    void aSimpleAnswerNoAnalystsDomainTouches_finishesAfterEvaluationAndTheSynthesisIsToldNobodyReviewed()
            throws Exception {
        start("{\"selected\":[\"docs-search\"],\"brief\":\"Look it up.\",\"technologies\":[\"docs\"]}",
                "What does the install page say?");
        send(T, "docs-search", "agree", "The page says version 3.", null);
        settle(T, EVALUATION_TO_REVIEW);
        awaitTypes(T, 1, "thread_closed");

        assertTrue(skippedReview(), "synthesis began straight from evaluation");
        assertTrue(reviewRosters().isEmpty(), "no review roster was ever made");
        var prompt = ArgumentCaptor.forClass(String.class);
        verify(chatService, atLeastOnce()).simpleLlmCallWithTokens(any(), prompt.capture());
        assertTrue(prompt.getAllValues().stream().anyMatch(p -> p.contains("- Review: not convened")),
                "the synthesis is told no reviewer checked the answer, so the answer can say what was checked");
    }

    @Test
    void aFindingInAnalystsDomainIsNeverFinishedWithoutItsFactChecker() throws Exception {
        start("{\"selected\":[\"proxmox-pve\"],\"brief\":\"Read.\",\"technologies\":[\"proxmox\"]}");
        send(T, PVE, "agree", "Three nodes.", null);
        settle(T, EVALUATION_TO_REVIEW);
        awaitTypes(T, 1, "review_started");

        assertEquals(List.of("[" + PROXMOX_ADVISOR + "]"), reviewRosters());
        assertTrue(!skippedReview());
    }

    @Test
    void aSimpleAnswerWithADissentingFinding_isStillReviewed() throws Exception {
        start("{\"selected\":[\"docs-search\"],\"brief\":\"Look it up.\",\"technologies\":[\"docs\"]}",
                "What does the install page say?");
        send(T, "docs-search", "concern", "The page may be out of date.", null);
        settle(T, EVALUATION_TO_REVIEW);
        awaitTypes(T, 1, "review_started");

        assertTrue(!skippedReview(), "a concern is never finished without a review");
        assertEquals(1, reviewRosters().size());
    }
}
