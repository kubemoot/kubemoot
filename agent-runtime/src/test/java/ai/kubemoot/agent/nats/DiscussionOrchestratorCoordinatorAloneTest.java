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
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.ArgumentMatchers.anyString;
import static org.mockito.Mockito.atLeastOnce;
import static org.mockito.Mockito.mock;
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
    private static final String ANSWER = "{\"selected\": [], \"brief\": \"A geography question.\", \"answer\": \"Paris.\", \"technologies\": []}";
    private static final String SELECTS_NODES = "{\"selected\": [\"k8s-nodes\"], \"brief\": \"Check the nodes.\", \"technologies\": []}";

    private DiscussionOrchestrator orchestrator;
    private ChatService chatService;
    private ResumeSearchClient resumeSearchClient;
    private KeyValue kv;
    private NatsConnectionProvider natsProvider;

    @BeforeEach
    void setUp() throws Exception {
        natsProvider = mock(NatsConnectionProvider.class);
        chatService = mock(ChatService.class);
        resumeSearchClient = mock(ResumeSearchClient.class);
        kv = mock(KeyValue.class);
        var conn = mock(Connection.class);
        when(conn.keyValue(anyString())).thenReturn(kv);
        when(natsProvider.getConnection()).thenReturn(conn);
        when(natsProvider.scope()).thenReturn(new CrewScope("crew-ns", "demo"));
        orchestrator = orchestratorWithAnswerDirectly(true);
    }

    private DiscussionOrchestrator orchestratorWithAnswerDirectly(boolean answerDirectly) {
        var properties = mock(AgentProperties.class);
        when(properties.crew()).thenReturn(Optional.of("demo"));
        var discuss = mock(AgentProperties.Discuss.class);
        var triageModel = mock(AgentProperties.TriageModel.class);
        when(properties.discuss()).thenReturn(discuss);
        when(properties.agentName()).thenReturn("test-coordinator");
        when(discuss.coordinator()).thenReturn(true);
        when(discuss.answerDirectly()).thenReturn(answerDirectly);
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
        return new DiscussionOrchestrator(natsProvider, properties, chatService,
                new DiscussionMetrics(new SimpleMeterRegistry()), mock(LatencyTracker.class), resumeSearchClient);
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
        org.awaitility.Awaitility.await().atMost(java.time.Duration.ofSeconds(5)).pollInterval(java.time.Duration.ofMillis(5))
                .until(() -> orchestrator.llmTasksInFlight() == 0);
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
    void theEdgeFiresOnceHoweverOftenTheCheckerTicks() throws Exception {
        kvHolds(NO_AGENTS, 1);
        when(chatService.simpleLlmCallWithTokens(any(), anyString()))
                .thenReturn(new ChatService.SimpleLlmResult(ANSWER, 1, 1));
        var state = advisoryThread("ticks");
        orchestrator.registerPendingForTest(state.threadId);

        orchestrator.checkThreadTransition(state, Instant.now());
        orchestrator.checkThreadTransition(state, Instant.now());
        orchestrator.checkThreadTransition(state, Instant.now());
        awaitLlmIdle();
        // a later tick at a much later time changes nothing: the thread is closed, not waiting on a grace window
        orchestrator.checkThreadTransition(state, Instant.now().plusSeconds(3600));

        assertEquals(DiscussionOrchestrator.Phase.CLOSED, state.phase);
        verify(chatService, times(1)).simpleLlmCallWithTokens(any(), anyString());
        assertTrue(state.phaseRoster.get().members().isEmpty(), "no evaluation roster was ever made");
    }

    @Test
    void withAnswerDirectlyOffALoneCoordinatorGoesStraightToSynthesis() throws Exception {
        orchestrator = orchestratorWithAnswerDirectly(false);
        kvHolds(NO_AGENTS, 1);
        // the only call is the synthesis: the reasoning call is not made, its answer would not be honored
        when(chatService.simpleLlmCallWithTokens(any(), anyString()))
                .thenReturn(new ChatService.SimpleLlmResult("Paris.", 3, 2));
        var state = advisoryThread("flag-off");
        orchestrator.registerPendingForTest(state.threadId);

        orchestrator.checkThreadTransition(state, Instant.now());
        awaitLlmIdle();

        verify(chatService, times(1)).simpleLlmCallWithTokens(any(), anyString());
        verifyNoInteractions(resumeSearchClient);
        assertEquals(DiscussionOrchestrator.Phase.CLOSED, state.phase,
                "synthesis wrote the answer; the thread never entered EVALUATING");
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

        verify(chatService, times(2)).simpleLlmCallWithTokens(any(), anyString());
        assertEquals(DiscussionOrchestrator.Phase.CLOSED, state.phase,
                "the synthesis answered; the thread never returned to EVALUATING");
    }

    @Test
    void oneAddedAgentRestoresTheNormalPath() throws Exception {
        kvHolds(NO_AGENTS, 1);
        assertTrue(DiscussionOrchestrator.crewHasNoMembers(orchestrator.loadCrewResumes()));
        kvHolds(ONE_AGENT, 2);
        assertFalse(DiscussionOrchestrator.crewHasNoMembers(orchestrator.loadCrewResumes()));

        when(chatService.simpleLlmCallWithTokens(any(), anyString()))
                .thenReturn(new ChatService.SimpleLlmResult(SELECTS_NODES, 1, 1));
        var state = advisoryThread("with-agent");
        orchestrator.registerPendingForTest(state.threadId);

        orchestrator.checkThreadTransition(state, Instant.now());
        awaitLlmIdle();

        assertEquals(DiscussionOrchestrator.Phase.EVALUATING, state.phase, "the evaluation phase runs as it does today");
        assertTrue(state.innerCircle != null && state.innerCircle.contains("k8s-nodes"), "the agent was convened");
    }

    @Test
    void anAgentAddedAfterADirectAnswerMakesTheNextDiscussionNormal() throws Exception {
        kvHolds(NO_AGENTS, 1);
        when(chatService.simpleLlmCallWithTokens(any(), anyString()))
                .thenReturn(new ChatService.SimpleLlmResult(ANSWER, 1, 1));
        var first = advisoryThread("before");
        orchestrator.registerPendingForTest(first.threadId);
        orchestrator.checkThreadTransition(first, Instant.now());
        awaitLlmIdle();
        assertEquals(DiscussionOrchestrator.Phase.CLOSED, first.phase, "the first question was answered directly");

        kvHolds(ONE_AGENT, 2);
        when(chatService.simpleLlmCallWithTokens(any(), anyString()))
                .thenReturn(new ChatService.SimpleLlmResult(SELECTS_NODES, 1, 1));
        var second = advisoryThread("after");
        orchestrator.registerPendingForTest(second.threadId);
        orchestrator.checkThreadTransition(second, Instant.now());
        awaitLlmIdle();

        assertEquals(DiscussionOrchestrator.Phase.EVALUATING, second.phase, "the next discussion takes the normal path");
        assertEquals(DiscussionOrchestrator.Phase.CLOSED, first.phase, "the first thread is unchanged");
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
    void aCrewWithSkillsAndNoAgentsAnswersDirectly() throws Exception {
        kvHolds(ONLY_SKILLS, 1);
        when(chatService.simpleLlmCallWithTokens(any(), anyString()))
                .thenReturn(new ChatService.SimpleLlmResult(ANSWER, 1, 1));
        var state = advisoryThread("skills-only");
        orchestrator.registerPendingForTest(state.threadId);

        orchestrator.checkThreadTransition(state, Instant.now());
        awaitLlmIdle();

        assertEquals(DiscussionOrchestrator.Phase.CLOSED, state.phase);
        verifyNoInteractions(resumeSearchClient);
    }

    @Test
    void anAbsentCatalogTakesTheNormalPath() throws Exception {
        when(kv.get(anyString())).thenReturn(null);
        var state = advisoryThread("unknown");
        orchestrator.registerPendingForTest(state.threadId);
        when(chatService.simpleLlmCallWithTokens(any(), anyString()))
                .thenReturn(new ChatService.SimpleLlmResult(ANSWER, 1, 1));

        orchestrator.checkThreadTransition(state, Instant.now());
        awaitLlmIdle();

        assertEquals(DiscussionOrchestrator.Phase.EVALUATING, state.phase);
        verify(resumeSearchClient, atLeastOnce()).isAvailable(); // the evaluating path's pre-filter ran
    }

    /** The catalog read blocks until released, so a test acts between the dispatch and the edge's task. */
    private java.util.concurrent.CountDownLatch holdTheLookup(String json) throws Exception {
        var entered = new java.util.concurrent.CountDownLatch(1);
        var release = new java.util.concurrent.CountDownLatch(1);
        var entry = mock(KeyValueEntry.class);
        when(entry.getValue()).thenReturn(json.getBytes(StandardCharsets.UTF_8));
        when(entry.getRevision()).thenReturn(1L);
        when(kv.get(anyString())).thenAnswer(call -> {
            entered.countDown();
            assertTrue(release.await(5, java.util.concurrent.TimeUnit.SECONDS), "the test releases the lookup");
            return entry;
        });
        holdRelease = release;
        return entered;
    }

    private java.util.concurrent.CountDownLatch holdRelease;

    @Test
    void aThreadStoppedBeforeTheEdgeRunsStaysClosedAndCallsNoModel() throws Exception {
        var entered = holdTheLookup(NO_AGENTS);
        var state = advisoryThread("stopped");
        orchestrator.registerPendingForTest(state.threadId);

        orchestrator.checkThreadTransition(state, Instant.now());
        assertTrue(entered.await(5, java.util.concurrent.TimeUnit.SECONDS), "the edge's task is running");
        orchestrator.handleStopRequest(state, state.threadId, "dashboard");
        assertEquals(DiscussionOrchestrator.Phase.CLOSED, state.phase, "the stop closed the thread");
        holdRelease.countDown();
        awaitLlmIdle();

        assertEquals(DiscussionOrchestrator.Phase.CLOSED, state.phase, "the edge did not reopen the thread");
        verifyNoInteractions(chatService);
        verifyNoInteractions(resumeSearchClient);
    }

    @Test
    void aThreadPausedBeforeTheEdgeRunsIsLeftAloneAndCanDispatchAgainOnResume() throws Exception {
        var entered = holdTheLookup(NO_AGENTS);
        var state = advisoryThread("paused");
        orchestrator.registerPendingForTest(state.threadId);

        orchestrator.checkThreadTransition(state, Instant.now());
        assertTrue(entered.await(5, java.util.concurrent.TimeUnit.SECONDS));
        state.phase = DiscussionOrchestrator.Phase.PAUSED;
        holdRelease.countDown();
        awaitLlmIdle();

        assertEquals(DiscussionOrchestrator.Phase.PAUSED, state.phase);
        assertFalse(state.advisoryDispatched.get(), "the dispatch is released, so the resumed thread's next tick starts it");
        verifyNoInteractions(chatService);
    }

    @Test
    void aRefusedSubmitReleasesTheDispatchAndRethrows() throws Exception {
        kvHolds(NO_AGENTS, 1);
        orchestrator.stopLlmExecutor();
        var state = advisoryThread("refused");

        assertThrows(RuntimeException.class, () -> orchestrator.checkThreadTransition(state, Instant.now()));

        assertFalse(state.advisoryDispatched.get(), "nothing is queued, so a later tick may dispatch again");
        assertEquals(DiscussionOrchestrator.Phase.ADVISORY, state.phase);
    }

    @Test
    void aPauseNeverSavesAPhaseTheEdgeJustLeft() throws Exception {
        // Pause reads ADVISORY while the edge's task claims it: with the check and the write under the same lock
        // the pause either comes first (the claim fails) or sees the claimed phase. Saving ADVISORY after a
        // successful claim would restore a thread whose dispatch is spent, and it would sit until the ceiling.
        var pool = java.util.concurrent.Executors.newFixedThreadPool(2);
        try {
            for (int round = 0; round < 5000; round++) {
                var state = advisoryThread("race-" + round);
                var start = new java.util.concurrent.CyclicBarrier(2);
                var claimed = pool.submit(() -> {
                    start.await();
                    return state.claimAdvisory(DiscussionOrchestrator.Phase.EVALUATING);
                });
                var saved = pool.submit(() -> {
                    start.await();
                    return state.pause();
                });
                boolean won = claimed.get();
                var savedPhase = saved.get();
                if (won) {
                    assertTrue(savedPhase == null || savedPhase == DiscussionOrchestrator.Phase.EVALUATING,
                            "round " + round + ": a claimed edge was paused as " + savedPhase);
                } else {
                    assertEquals(DiscussionOrchestrator.Phase.ADVISORY, savedPhase, "round " + round + ": the pause came first");
                }
            }
        } finally {
            pool.shutdownNow();
        }
    }

    @Test
    void aResumeRestoresAnAdvisoryThreadThatItsDispatchCanStartAgain() throws Exception {
        var entered = holdTheLookup(NO_AGENTS);
        var state = advisoryThread("pause-resume");
        orchestrator.registerPendingForTest(state.threadId);
        orchestrator.checkThreadTransition(state, Instant.now());
        assertTrue(entered.await(5, java.util.concurrent.TimeUnit.SECONDS));

        assertEquals(DiscussionOrchestrator.Phase.ADVISORY, state.pause(), "paused before the edge claimed");
        holdRelease.countDown();
        awaitLlmIdle();
        assertFalse(state.advisoryDispatched.get(), "the lost claim released the dispatch");
        assertEquals(DiscussionOrchestrator.Phase.ADVISORY, state.resume());

        kvHolds(NO_AGENTS, 1);
        when(chatService.simpleLlmCallWithTokens(any(), anyString()))
                .thenReturn(new ChatService.SimpleLlmResult(ANSWER, 1, 1));
        orchestrator.checkThreadTransition(state, Instant.now());
        awaitLlmIdle();

        assertEquals(DiscussionOrchestrator.Phase.CLOSED, state.phase, "the resumed thread's next tick started the edge");
    }
}
