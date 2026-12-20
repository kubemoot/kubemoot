package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.chat.ChatService;
import ai.kubemoot.agent.config.AgentProperties;
import ai.kubemoot.agent.rag.ResumeSearchClient;
import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import io.micrometer.core.instrument.simple.SimpleMeterRegistry;
import io.nats.client.Connection;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import org.mockito.Mockito;

import java.util.ArrayList;
import java.util.List;
import java.util.Optional;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.when;

/**
 * Failures the agents caused themselves (a refused query, a missing resource) are a gather gap,
 * not an infrastructure gap: the log, the signal, the onboarding hint and the closing note say so.
 */
class DiscussionOrchestratorGatherGapTest {

    private static final String ANSWER = "Here is what I found.";
    private static final String NODE_404 = "{\"error\": \"nodes \\\"gpu-9\\\" not found (404 Not Found)\"}";
    private static final String PROMETHEUS_400 =
            "{\"error\": \"Prometheus returned HTTP 400 Bad Request: parse error\"}";
    private static final String CONNECTION_REFUSED = "{\"error\": \"Connection refused\"}";
    private static final String SAME_TOOL = "same_tool_repeated";
    private static final String GATHER_FAILED = "gather_failed";
    private static final String GAP_DETECTED = "gap_detected";
    private static final String UNREACHED = "Some sources could not be reached";
    private static final String NO_ANSWER = "Some sources were reached but gave no usable answer";
    private static final String TAIL = "This answer does not include what they would have provided.";
    private static final String GENERAL = "general";
    private static final String GPU = "gpu";
    private static final String NODES = "nodes";
    private static final String DISK = "disk";
    private static final String RESUMES = "["
            + "{\"name\":\"gpu\",\"description\":\"Reads GPU metrics\"},"
            + "{\"name\":\"nodes\",\"description\":\"Reads node state\"},"
            + "{\"name\":\"disk\",\"description\":\"Reads disk health\"}]";

    private DiscussionOrchestrator orchestrator;
    private Connection conn;

    @BeforeEach
    void setUp() {
        var properties = mock(AgentProperties.class);
        var discuss = mock(AgentProperties.Discuss.class);
        var triageModel = mock(AgentProperties.TriageModel.class);
        var onboarding = mock(AgentProperties.Onboarding.class);
        when(properties.discuss()).thenReturn(discuss);
        when(properties.agentName()).thenReturn("coordinator");
        when(properties.triageModel()).thenReturn(triageModel);
        when(properties.onboarding()).thenReturn(onboarding);
        when(onboarding.enabled()).thenReturn(true);
        when(triageModel.timeoutSeconds()).thenReturn(120);
        when(discuss.coordinator()).thenReturn(true);
        when(discuss.channels()).thenReturn(Optional.of(GENERAL));
        conn = mock(Connection.class);
        var provider = mock(NatsConnectionProvider.class);
        when(provider.getConnection()).thenReturn(conn);
        when(provider.scope()).thenReturn(CrewScope.of("ns-a", "crew-a"));
        orchestrator = new DiscussionOrchestrator(provider, properties, mock(ChatService.class),
                new DiscussionMetrics(new SimpleMeterRegistry()), mock(LatencyTracker.class),
                mock(ResumeSearchClient.class));
    }

    private static DiscussionOrchestrator.ThreadState failed(String... agentTypeError) {
        var state = new DiscussionOrchestrator.ThreadState("t1");
        for (int i = 0; i < agentTypeError.length; i += 3) {
            state.failureSignals.put(agentTypeError[i], "failed");
            state.failureTypes.put(agentTypeError[i], agentTypeError[i + 1]);
            state.failureErrors.put(agentTypeError[i], agentTypeError[i + 2]);
        }
        return state;
    }

    private List<String> logWhile(Runnable action) {
        var logger = org.jboss.logmanager.Logger.getLogger(DiscussionOrchestrator.class.getName());
        var records = new ArrayList<String>();
        var handler = new java.util.logging.Handler() {
            @Override public void publish(java.util.logging.LogRecord r) {
                records.add(r.getLevel() + " " + new java.util.logging.SimpleFormatter().formatMessage(r));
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
            action.run();
        } finally {
            logger.removeHandler(handler);
        }
        return records;
    }

    private JsonNode publishedGapMetadata() throws Exception {
        for (var invocation : Mockito.mockingDetails(conn).getInvocations()) {
            for (Object arg : invocation.getArguments()) {
                if (arg instanceof byte[] payload) {
                    var node = new ObjectMapper().readTree(payload);
                    if (GAP_DETECTED.equals(node.path("messageType").asText())) {
                        return node.path("metadata");
                    }
                }
            }
        }
        throw new AssertionError("no gap_detected was published");
    }

    @Test
    void everyFailureTheAgentsOwn_isAGatherGap() {
        var state = failed(GPU, GATHER_FAILED, PROMETHEUS_400, NODES, SAME_TOOL, NODE_404);

        assertEquals(DiscussionOrchestrator.GapType.GATHER_GAP, DiscussionOrchestrator.classifyNoAgreeGap(state));
    }

    @Test
    void oneInfrastructureFailure_makesItAnInfrastructureGap() {
        var state = failed(GPU, GATHER_FAILED, PROMETHEUS_400, DISK, SAME_TOOL, CONNECTION_REFUSED);

        assertEquals(DiscussionOrchestrator.GapType.INFRASTRUCTURE_GAP, DiscussionOrchestrator.classifyNoAgreeGap(state));
    }

    @Test
    void aFailureWithNoEvidence_staysInfrastructure() {
        var state = new DiscussionOrchestrator.ThreadState("t1");
        state.failureSignals.put(GPU, "timed out");

        assertEquals(DiscussionOrchestrator.GapType.INFRASTRUCTURE_GAP, DiscussionOrchestrator.classifyNoAgreeGap(state));
    }

    @Test
    void aToolGapConcern_stillWinsOverFailures() {
        var state = failed(GPU, GATHER_FAILED, PROMETHEUS_400);
        state.concernSignals.put("tooler", "needs a calendar tool");

        assertEquals(DiscussionOrchestrator.GapType.TOOL_GAP, DiscussionOrchestrator.classifyNoAgreeGap(state));
    }

    @Test
    void aGatherGap_logsAtInfoWithEachFailureType_andNoOperatorGuidance() {
        var state = failed(GPU, GATHER_FAILED, PROMETHEUS_400, NODES, SAME_TOOL, NODE_404);

        var records = logWhile(() -> orchestrator.detectAndAppendGapHint(state, ANSWER, 0, GENERAL));

        assertTrue(records.stream().anyMatch(r -> r.startsWith("INFO") && r.contains("gather gap")
                && r.contains("gpu=gather_failed") && r.contains("nodes=same_tool_repeated")), records.toString());
        assertTrue(records.stream().noneMatch(r -> r.contains(DiscussionOrchestrator.OPERATOR_GUIDANCE)
                || r.contains("infrastructure gap")), records.toString());
    }

    @Test
    void aGatherGap_publishesItsTypeAndAddsNoOnboardingHint() throws Exception {
        var state = failed(GPU, GATHER_FAILED, PROMETHEUS_400, NODES, SAME_TOOL, NODE_404);

        String answer = orchestrator.detectAndAppendGapHint(state, ANSWER, 0, GENERAL);

        var metadata = publishedGapMetadata();
        assertEquals("GATHER_GAP", metadata.path(MetaKeys.GAP_TYPE).asText());
        assertTrue(metadata.path("reason").asText().contains("could not get a usable answer"));
        assertFalse(answer.contains("onboard"), answer);
        assertTrue(answer.contains(NO_ANSWER), answer);
        assertFalse(answer.contains(UNREACHED), answer);
    }

    @Test
    void anInfrastructureGap_publishesItsTypeAndKeepsItsWording() throws Exception {
        var state = failed(DISK, SAME_TOOL, CONNECTION_REFUSED);

        String answer = orchestrator.detectAndAppendGapHint(state, ANSWER, 0, GENERAL);

        assertEquals("INFRASTRUCTURE_GAP", publishedGapMetadata().path(MetaKeys.GAP_TYPE).asText());
        assertTrue(answer.contains(UNREACHED), answer);
        assertFalse(answer.contains(NO_ANSWER), answer);
    }

    @Test
    void theNote_forAgentCausedFailures_saysReachedButNoUsableAnswerWithTheAffectedPhrases() {
        var state = failed(GPU, GATHER_FAILED, PROMETHEUS_400, NODES, SAME_TOOL, NODE_404);

        var note = DiscussionOrchestrator.failedSourcesNote(state, RESUMES);

        assertEquals("\n\n---\n" + NO_ANSWER
                + " (affected: Reads GPU metrics; Reads node state)."
                + " " + TAIL, note);
    }

    @Test
    void theNote_forInfrastructureFailures_keepsTodaysWording() {
        var state = failed(DISK, SAME_TOOL, CONNECTION_REFUSED);

        assertEquals("\n\n---\n" + UNREACHED + " (affected: Reads disk health)."
                + " " + TAIL,
                DiscussionOrchestrator.failedSourcesNote(state, RESUMES));
    }

    @Test
    void theNote_forMixedFailures_listsBoth() {
        var state = failed(GPU, GATHER_FAILED, PROMETHEUS_400, DISK, SAME_TOOL, CONNECTION_REFUSED);

        assertEquals("\n\n---\n" + UNREACHED + " (affected: Reads disk health)."
                + " " + NO_ANSWER + " (affected: Reads GPU metrics)."
                + " " + TAIL,
                DiscussionOrchestrator.failedSourcesNote(state, RESUMES));
    }

    @Test
    void theNote_withoutResumes_stillNamesNoOneAndKeepsTheCauseWording() {
        var state = failed(GPU, GATHER_FAILED, PROMETHEUS_400);

        assertEquals("\n\n---\n" + NO_ANSWER + "."
                + " " + TAIL,
                DiscussionOrchestrator.failedSourcesNote(state, null));
    }

    @Test
    void afterARestart_withTheFailureMapsEmpty_everyFailureIsInfrastructure() {
        var state = new DiscussionOrchestrator.ThreadState("t1");
        state.failureSignals.put(GPU, "NO_DATA");
        state.failureSignals.put(NODES, "failed");

        assertEquals(DiscussionOrchestrator.GapType.INFRASTRUCTURE_GAP, DiscussionOrchestrator.classifyNoAgreeGap(state));
        assertEquals("\n\n---\n" + UNREACHED + " (affected: Reads GPU metrics; Reads node state). " + TAIL,
                DiscussionOrchestrator.failedSourcesNote(state, RESUMES));
    }

    @Test
    void aBareNoDataDeclaration_withoutARefusalMarker_staysInfrastructure() {
        var state = failed(GPU, GATHER_FAILED, "the tool returned an error");

        assertEquals(DiscussionOrchestrator.GapType.INFRASTRUCTURE_GAP, DiscussionOrchestrator.classifyNoAgreeGap(state));
    }

    @Test
    void theGapTypeWireValue_isTheNameOfTheGatherGap() {
        assertEquals(MetaKeys.GAP_GATHER, DiscussionOrchestrator.GapType.GATHER_GAP.name());
    }

    @Test
    void aFailureSignal_recordsItsLastErrorForTheClassification() {
        var state = new DiscussionOrchestrator.ThreadState("t1");
        var msg = new ObjectMapper().createObjectNode();
        var meta = msg.putObject("metadata");
        meta.put("failureType", SAME_TOOL);
        meta.put("lastError", NODE_404);

        orchestrator.handleAgentSignal(state, NODES, "failure", "Tool failed 2 times", msg);

        assertEquals(NODE_404, state.failureErrors.get(NODES));
        assertEquals(DiscussionOrchestrator.GapType.GATHER_GAP, DiscussionOrchestrator.classifyNoAgreeGap(state));
    }
}
