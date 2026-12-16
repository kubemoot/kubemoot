package ai.kubemoot.agent.nats;

import org.junit.jupiter.api.Test;

import java.time.Instant;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;

/**
 * The coordinator of a crew that called another crew does not settle its thread while the call has no outcome,
 * and goes on the moment it has one, whether an answer or a refusal. Nothing here waits for a time to pass.
 */
class DiscussionOrchestratorPeerHoldTest extends CoordinatorThreadTestBase {

    private static final String CALLING = "{\"requestId\":\"t1-c0\",\"peerCrew\":\"other\",\"peerOutcome\":\"calling\"}";
    private static final String SETTLED = "{\"requestId\":\"t1-c0\",\"peerCrew\":\"other\",\"peerOutcome\":\"settled\"}";
    private static final String GATEWAY = "discussion-gateway";

    @Override
    protected boolean withBus() {
        return true;
    }

    private DiscussionOrchestrator.Phase phase(String t) {
        return orchestrator.threadForTest(t).phase;
    }

    private void everyoneAgrees(String t) throws Exception {
        selection = SELECT_TWO;
        send(t, "human", "thread_start", "How many rows?", "{\"crew\":\"crew\",\"namespace\":\"ns\"}");
        advanceThroughAdvisory(t);
        send(t, GATEWAY, "peer_answer", "The call is made.", CALLING);
        send(t, "k8s-metrics", "agree", "12 rows", null);
        send(t, "k8s-workloads", "agree", "11 pods", null);
    }

    @Test
    void aCallWithNoOutcomeHoldsThePhaseAndItsAnswerReleasesIt() throws Exception {
        everyoneAgrees("t1");
        int logged = forThread("t1").size();
        orchestrator.checkThreadTransition(orchestrator.threadForTest("t1"), Instant.now().plusSeconds(60));
        assertEquals(logged, forThread("t1").size(), "the held phase decided nothing");
        assertEquals(DiscussionOrchestrator.Phase.EVALUATING, phase("t1"), "the call has no outcome yet");

        send("t1", GATEWAY, "peer_answer", "The other crew says 12.", SETTLED);
        settle("t1", EVALUATION_TO_REVIEW);

        assertTrue(phase("t1") != DiscussionOrchestrator.Phase.EVALUATING, "the outcome released the hold");
    }

    @Test
    void theBeginningOfACallIsNotPutBeforeTheTableAsAnAnswer() throws Exception {
        everyoneAgrees("t2");

        assertTrue(orchestrator.threadForTest("t2").messages.stream()
                .noneMatch(m -> "peer_answer".equals(m.messageType())), "only the call's outcome is evidence");
    }

    @Test
    void aThreadWithNoCallSettlesAsItAlwaysDid() throws Exception {
        selection = SELECT_TWO;
        send("t3", "human", "thread_start", "How many rows?", "{\"crew\":\"crew\",\"namespace\":\"ns\"}");
        advanceThroughAdvisory("t3");
        send("t3", "k8s-metrics", "agree", "12 rows", null);
        send("t3", "k8s-workloads", "agree", "11 pods", null);
        settle("t3", EVALUATION_TO_REVIEW);

        assertTrue(phase("t3") != DiscussionOrchestrator.Phase.EVALUATING);
    }
}
