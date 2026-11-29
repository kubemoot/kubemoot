package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.chat.ChatService;
import ai.kubemoot.agent.config.AgentProperties;
import ai.kubemoot.agent.rag.ResumeSearchClient;
import io.micrometer.core.instrument.simple.SimpleMeterRegistry;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;

import java.util.Optional;
import java.util.regex.Pattern;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.when;

/**
 * A published answer never carries operator instructions: what an operator should check goes to
 * the log and the gap-detected signal, and the answer says only what the reader needs.
 */
class DiscussionOrchestratorAnswerWordingTest {

    private static final Pattern OPERATOR_WORDING = Pattern.compile("operator|logs|mcp|timeline|dashboard",
            Pattern.CASE_INSENSITIVE);
    private static final String ANSWER = "Here is what I found.";

    private DiscussionOrchestrator orchestrator;
    private AgentProperties.Onboarding onboarding;

    @BeforeEach
    void setUp() {
        var properties = mock(AgentProperties.class);
        var discuss = mock(AgentProperties.Discuss.class);
        var triageModel = mock(AgentProperties.TriageModel.class);
        onboarding = mock(AgentProperties.Onboarding.class);
        when(properties.discuss()).thenReturn(discuss);
        when(properties.agentName()).thenReturn("coordinator");
        when(properties.triageModel()).thenReturn(triageModel);
        when(properties.onboarding()).thenReturn(onboarding);
        when(onboarding.enabled()).thenReturn(true);
        when(triageModel.timeoutSeconds()).thenReturn(120);
        when(discuss.coordinator()).thenReturn(true);
        when(discuss.channels()).thenReturn(Optional.of("general"));
        orchestrator = new DiscussionOrchestrator(mock(NatsConnectionProvider.class), properties,
                mock(ChatService.class), new DiscussionMetrics(new SimpleMeterRegistry()),
                mock(LatencyTracker.class), mock(ResumeSearchClient.class));
    }

    private String publish(DiscussionOrchestrator.ThreadState state, String response) {
        return orchestrator.detectAndAppendGapHint(state, response, 0, "general");
    }

    @Test
    void anInfrastructureFailure_addsOnlyPlainWording() {
        var state = new DiscussionOrchestrator.ThreadState("t1");
        state.failureSignals.put("library-search", "Tool 'search_oreilly_content' failed 2 times");
        state.failedSources.add("search_oreilly_content");

        String answer = publish(state, ANSWER);

        assertTrue(answer.startsWith(ANSWER));
        assertTrue(answer.contains("Some sources could not be reached."), answer);
        assertFalse(answer.contains("search_oreilly_content"), answer);
        assertFalse(OPERATOR_WORDING.matcher(answer).find(), answer);
        assertFalse(answer.contains("library-search"), answer);
    }

    @Test
    void anInfrastructureFailureWithNoNamedSource_stillSaysPlainly() {
        var state = new DiscussionOrchestrator.ThreadState("t1");
        state.failureSignals.put("library-search", "timed out");

        String answer = publish(state, ANSWER);

        assertTrue(answer.contains("Some sources could not be reached."), answer);
        assertFalse(OPERATOR_WORDING.matcher(answer).find(), answer);
    }

    @Test
    void theOperatorGuidance_isLoggedAndNotPublished() {
        var logger = org.jboss.logmanager.Logger.getLogger(DiscussionOrchestrator.class.getName());
        var records = new java.util.ArrayList<String>();
        var handler = new java.util.logging.Handler() {
            @Override public void publish(java.util.logging.LogRecord r) {
                records.add(new java.util.logging.SimpleFormatter().formatMessage(r));
            }
            @Override public void flush() {
                // nothing is buffered
            }
            @Override public void close() {
                // nothing to release
            }
        };
        logger.addHandler(handler);
        try {
            var state = new DiscussionOrchestrator.ThreadState("t1");
            state.failureSignals.put("library-search", "timed out");

            String answer = publish(state, ANSWER);

            assertTrue(records.stream().anyMatch(r -> r.contains("library-search")
                    && r.contains(DiscussionOrchestrator.OPERATOR_GUIDANCE)), records.toString());
            assertFalse(answer.contains(DiscussionOrchestrator.OPERATOR_GUIDANCE), answer);
        } finally {
            logger.removeHandler(handler);
        }
    }

    @Test
    void theGapTypeStaysInfrastructure_soTheSignalAndMetricsKeepTheirMeaning() {
        var state = new DiscussionOrchestrator.ThreadState("t1");
        state.failureSignals.put("library-search", "timed out");

        assertEquals(DiscussionOrchestrator.GapType.INFRASTRUCTURE_GAP,
                DiscussionOrchestrator.classifyNoAgreeGap(state));
    }

    @Test
    void aToolGap_keepsTheOnboardingHintWithoutOperatorWording() {
        var state = new DiscussionOrchestrator.ThreadState("t1");
        state.concernSignals.put("tooler", "needs a calendar tool");

        String answer = publish(state, ANSWER);

        assertTrue(answer.contains("reply: `onboard <tool-domain>`"), answer);
        assertFalse(OPERATOR_WORDING.matcher(answer).find(), answer);
    }

    @Test
    void aToolerGap_keepsTheOnboardingHintWithoutOperatorWording() {
        var state = new DiscussionOrchestrator.ThreadState("t1");
        state.standAsideSignals.add("tooler");

        String response = "No tooler covers this; you could onboard one.";
        String answer = publish(state, response);

        assertTrue(answer.contains("reply: `onboard <domain>`"), answer);
        assertFalse(OPERATOR_WORDING.matcher(answer.substring(response.length())).find(), answer);
    }

    @Test
    void standAsidesWithADirectAnswer_stillGetTheToolerGapHint() {
        var state = new DiscussionOrchestrator.ThreadState("t1");
        state.standAsideSignals.add("tooler");

        String response = "A pod is the smallest deployable unit.";
        String answer = publish(state, response);

        assertTrue(answer.startsWith(response), answer);
        assertTrue(answer.contains("reply: `onboard <domain>`"), answer);
    }

    @Test
    void withoutOnboarding_aGapOffersNoReplyNobodyWouldAnswer() {
        when(onboarding.enabled()).thenReturn(false);
        var toolGap = new DiscussionOrchestrator.ThreadState("t1");
        toolGap.concernSignals.put("tooler", "needs a calendar tool");
        var toolerGap = new DiscussionOrchestrator.ThreadState("t2");
        toolerGap.standAsideSignals.add("tooler");

        assertEquals(ANSWER, publish(toolGap, ANSWER));
        assertEquals(ANSWER, publish(toolerGap, ANSWER));
    }

    @Test
    void noGap_changesNothing() {
        var state = new DiscussionOrchestrator.ThreadState("t1");

        assertEquals(ANSWER, publish(state, ANSWER));
    }
}
