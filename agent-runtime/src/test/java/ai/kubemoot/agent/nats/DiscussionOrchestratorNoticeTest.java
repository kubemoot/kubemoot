package ai.kubemoot.agent.nats;

import org.junit.jupiter.api.Test;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;

/**
 * A notice from Kubemoot is a statement for the table: the coordinator keeps it with the
 * discussion's messages, so the synthesis and the reviewers read it, and never counts it as
 * an agent's signal.
 */
class DiscussionOrchestratorNoticeTest extends CoordinatorThreadTestBase {

    private static final String NOTICE = "The capability k8s-metrics asked for (tool-calling) could not be matched by "
            + "the accelerators available in the cluster. Its work ran on a lesser model (m:4b), so quality may be "
            + "lower and it may take longer.";

    @Test
    void aNoticeStaysOnTheTableAndIsNotASignal() throws Exception {
        String t = "t-notice";
        send(t, "human", "thread_start", "How many pods run?", "{\"crew\":\"crew\",\"namespace\":\"ns\"}");
        advanceThroughAdvisory(t);
        String phase = orchestrator.threadForTest(t).phase.name();

        send(t, "kubemoot", "notice", NOTICE, "{\"noticeAbout\":\"k8s-metrics\",\"unmetCapabilities\":[\"tool-calling\"]}");

        var state = orchestrator.threadForTest(t);
        assertEquals(phase, state.phase.name(), "a notice moves no phase");
        String last = String.valueOf(state.messages.get(state.messages.size() - 1));
        assertTrue(last.contains("notice") && last.contains("kubemoot") && last.contains(NOTICE),
                "the notice is kept with the discussion's messages: " + last);
        assertTrue(state.agreeSignals.isEmpty() && state.concernSignals.isEmpty(), "it is not an agent's verdict");
        agreesNow(t, "the notice is not a decision, so the rebuilt state is the same");
    }
}
