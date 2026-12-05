package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.chat.ChatService;
import ai.kubemoot.agent.config.AgentProperties;
import ai.kubemoot.agent.rag.ResumeSearchClient;
import io.micrometer.core.instrument.simple.SimpleMeterRegistry;
import io.nats.client.Connection;
import io.nats.client.KeyValue;
import io.nats.client.api.KeyValueEntry;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;

import java.nio.charset.StandardCharsets;
import java.time.Instant;
import java.util.Optional;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertNotNull;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.ArgumentMatchers.anyString;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.never;
import static org.mockito.Mockito.times;
import static org.mockito.Mockito.verify;
import static org.mockito.Mockito.verifyNoInteractions;
import static org.mockito.Mockito.when;

/**
 * A crew whose only member is the coordinator answers directly: the crew's state (the operator's
 * published resumes name no agent) takes the thread from ADVISORY to the direct answer, with no
 * triage, no evaluation phase and no wait. One added agent restores the normal path.
 */
class DiscussionOrchestratorCoordinatorAloneTest {

    private static final String NO_AGENTS = "[]";
    private static final String ONLY_SKILLS = "[{\"kind\":\"skill\",\"name\":\"gpu-sop\",\"description\":\"runbook\"}]";
    private static final String ONE_AGENT = "[{\"name\":\"k8s-nodes\",\"description\":\"nodes\",\"role\":\"tooler\"}]";
    private static final String ANSWER = "{\"selected\": [], \"brief\": \"Paris.\", \"technologies\": []}";

    private DiscussionOrchestrator orchestrator;
    private ChatService chatService;
    private ResumeSearchClient resumeSearchClient;
    private KeyValue kv;

    @BeforeEach
    void setUp() throws Exception {
        var natsProvider = mock(NatsConnectionProvider.class);
        chatService = mock(ChatService.class);
        resumeSearchClient = mock(ResumeSearchClient.class);
        var properties = mock(AgentProperties.class);
        when(properties.crew()).thenReturn(Optional.of("demo"));
        var discuss = mock(AgentProperties.Discuss.class);
        var triageModel = mock(AgentProperties.TriageModel.class);
        when(properties.discuss()).thenReturn(discuss);
        when(properties.agentName()).thenReturn("test-coordinator");
        when(discuss.coordinator()).thenReturn(true);
        when(discuss.channels()).thenReturn(Optional.of("kubernetes"));
        when(discuss.settleSeconds()).thenReturn(5);
        when(discuss.minEvalSeconds()).thenReturn(20);
        when(discuss.minReviewSeconds()).thenReturn(10);
        when(discuss.advisoryTimeoutSeconds()).thenReturn(10);
        when(discuss.evaluationTimeoutSeconds()).thenReturn(15);
        when(discuss.reviewTimeoutSeconds()).thenReturn(15);
        when(discuss.synthesisTimeoutSeconds()).thenReturn(90);
        when(discuss.evalGraceSeconds()).thenReturn(10);
        when(discuss.conversationMaxTurns()).thenReturn(10);
        when(discuss.conversationTtlMinutes()).thenReturn(1440);
        when(discuss.resumePreFilterTopK()).thenReturn(5);
        when(properties.triageModel()).thenReturn(triageModel);
        when(triageModel.timeoutSeconds()).thenReturn(120);
        orchestrator = new DiscussionOrchestrator(natsProvider, properties, chatService,
                new DiscussionMetrics(new SimpleMeterRegistry()), mock(LatencyTracker.class), resumeSearchClient);

        kv = mock(KeyValue.class);
        var conn = mock(Connection.class);
        when(conn.keyValue(anyString())).thenReturn(kv);
        when(natsProvider.getConnection()).thenReturn(conn);
        when(natsProvider.scope()).thenReturn(new CrewScope("crew-ns", "demo"));
    }

    private void kvHolds(String json, long revision) throws Exception {
        var entry = mock(KeyValueEntry.class);
        when(entry.getValue()).thenReturn(json.getBytes(StandardCharsets.UTF_8));
        when(entry.getRevision()).thenReturn(revision);
        when(kv.get(anyString())).thenReturn(entry);
    }

    private DiscussionOrchestrator.ThreadState advisoryThread(String id) {
        var state = new DiscussionOrchestrator.ThreadState(id);
        state.userQuery = "What is the capital of France?";
        state.phase = DiscussionOrchestrator.Phase.ADVISORY;
        state.phaseStarted = Instant.now();
        return state;
    }

    private void awaitLlmIdle() throws Exception {
        long deadline = System.nanoTime() + 5_000_000_000L;
        while (orchestrator.llmTasksInFlight() > 0 && System.nanoTime() < deadline) {
            Thread.sleep(5);
        }
        assertEquals(0, orchestrator.llmTasksInFlight(), "the coordinator's model call finished");
    }

    @Test
    void aCrewWithNoOtherAgentAnswersDirectlyAtTheFirstTick() throws Exception {
        kvHolds(NO_AGENTS, 1);
        when(chatService.simpleLlmCallWithTokens(any(), anyString()))
                .thenReturn(new ChatService.SimpleLlmResult(ANSWER, 10, 4));
        var state = advisoryThread("alone");
        var answer = orchestrator.registerPendingForTest(state.threadId);

        orchestrator.checkThreadTransition(state, Instant.now());
        awaitLlmIdle();

        assertEquals(DiscussionOrchestrator.Phase.CLOSED, state.phase, "answered and closed in one pass");
        assertEquals("Paris.", answer.getNow(null), "the coordinator's own answer is the response");
        assertNotNull(state.advisoryContent);
        assertFalse(state.advisoryPending.get());
        assertEquals(null, state.innerCircle, "no one is convened");
        verify(chatService, times(1)).simpleLlmCallWithTokens(any(), anyString());
        verifyNoInteractions(resumeSearchClient);
    }

    @Test
    void theThreadNeverEntersEvaluatingOrWaitsOnAClock() throws Exception {
        kvHolds(NO_AGENTS, 1);
        when(chatService.simpleLlmCallWithTokens(any(), anyString()))
                .thenReturn(new ChatService.SimpleLlmResult(ANSWER, 1, 1));
        var state = advisoryThread("no-eval");
        orchestrator.registerPendingForTest(state.threadId);

        orchestrator.checkThreadTransition(state, Instant.now());
        assertEquals(DiscussionOrchestrator.Phase.SYNTHESIZING, state.phase,
                "the edge out of ADVISORY goes to the answer, not to EVALUATING, before any model call returns");
        awaitLlmIdle();
        // a later tick at a later time changes nothing: the thread is closed, not waiting on a grace window
        orchestrator.checkThreadTransition(state, Instant.now().plusSeconds(3600));
        assertEquals(DiscussionOrchestrator.Phase.CLOSED, state.phase);
    }

    @Test
    void aCoordinatorThatSaysNothingFallsToSynthesisNotToAWait() throws Exception {
        kvHolds(NO_AGENTS, 1);
        when(chatService.simpleLlmCallWithTokens(any(), anyString()))
                .thenReturn(new ChatService.SimpleLlmResult("", 0, 0))
                .thenReturn(new ChatService.SimpleLlmResult("Paris.", 3, 2));
        var state = advisoryThread("silent");
        orchestrator.registerPendingForTest(state.threadId);

        orchestrator.checkThreadTransition(state, Instant.now());
        awaitLlmIdle();

        assertTrue(state.phase == DiscussionOrchestrator.Phase.CLOSED
                        || state.phase == DiscussionOrchestrator.Phase.SYNTHESIZING,
                "the synthesis answers; the thread never returns to EVALUATING");
    }

    @Test
    void oneAddedAgentRestoresTheNormalPath() throws Exception {
        kvHolds(NO_AGENTS, 1);
        assertTrue(DiscussionOrchestrator.crewHasNoMembers(orchestrator.loadCrewResumes()));
        kvHolds(ONE_AGENT, 2);
        assertFalse(DiscussionOrchestrator.crewHasNoMembers(orchestrator.loadCrewResumes()));

        when(chatService.simpleLlmCallWithTokens(any(), anyString()))
                .thenReturn(new ChatService.SimpleLlmResult(ANSWER, 1, 1));
        var state = advisoryThread("with-agent");
        orchestrator.registerPendingForTest(state.threadId);

        orchestrator.checkThreadTransition(state, Instant.now());

        assertEquals(DiscussionOrchestrator.Phase.EVALUATING, state.phase, "the evaluation phase runs as it does today");
        awaitLlmIdle();
    }

    @Test
    void emptyIsKnownOnlyFromAPublishedCatalog() {
        assertTrue(DiscussionOrchestrator.crewHasNoMembers(NO_AGENTS));
        assertTrue(DiscussionOrchestrator.crewHasNoMembers(ONLY_SKILLS), "a skill is not a member");
        assertFalse(DiscussionOrchestrator.crewHasNoMembers(null), "nothing published is unknown, not empty");
        assertFalse(DiscussionOrchestrator.crewHasNoMembers("  "));
        assertFalse(DiscussionOrchestrator.crewHasNoMembers("not json"));
        assertFalse(DiscussionOrchestrator.crewHasNoMembers("{\"name\":\"x\"}"), "not an array");
        assertFalse(DiscussionOrchestrator.crewHasNoMembers(ONE_AGENT));
    }

    @Test
    void anAbsentCatalogTakesTheNormalPath() throws Exception {
        when(kv.get(anyString())).thenReturn(null);
        var state = advisoryThread("unknown");
        orchestrator.registerPendingForTest(state.threadId);
        when(chatService.simpleLlmCallWithTokens(any(), anyString()))
                .thenReturn(new ChatService.SimpleLlmResult(ANSWER, 1, 1));

        orchestrator.checkThreadTransition(state, Instant.now());

        assertEquals(DiscussionOrchestrator.Phase.EVALUATING, state.phase);
        awaitLlmIdle();
        verify(chatService, never()).simpleLlmCallWithTokens(any(), org.mockito.ArgumentMatchers.contains("only member"));
    }
}
