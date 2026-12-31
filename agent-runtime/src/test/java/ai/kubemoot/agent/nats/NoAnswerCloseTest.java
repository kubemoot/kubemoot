package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.chat.ChatService;
import ai.kubemoot.agent.config.AgentProperties;
import ai.kubemoot.agent.nats.DiscussionOrchestrator.OrchestrateResult;
import java.util.List;
import java.util.concurrent.CopyOnWriteArrayList;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.TimeUnit;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.params.ParameterizedTest;
import org.junit.jupiter.params.provider.ValueSource;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.ArgumentMatchers.anyString;
import static org.mockito.Mockito.when;

/** A turn without an answer closes as not answered: never a marker, and no second synthesis call. */
class NoAnswerCloseTest extends CoordinatorThreadTestBase {

    private static final String QUESTION = "How many pods?";
    private static final String SYNTHESIZE_MARKER = "[SYNTHESIZE]";
    private static final String METRICS = "k8s-metrics";
    private static final String WORKLOADS = "k8s-workloads";
    private static final String ANALYST = "k8s-analyst";
    private static final String AGREE = "agree";
    private static final String FINDING = "11 pods";
    private static final String CALL_LIST = "[NO CALL agent=a tools=2: none]";
    private static final String SYNTHESIS = "synthesis";
    private static final String OUTCOME = "outcome";
    private static final String NO_ANSWER = "no_answer";
    private static final String TOOL_CALL_AS_TEXT = "[TOOLCALL 14]\n"
            + "{\"name\": \"signal\", \"arguments\": {\"tag\": \"panel-participation\", \"value\": \"NOTED\"}}\n"
            + "</tool_call>";

    private volatile String reply = "Eleven pods.";
    private final List<String> synthesisInputs = new CopyOnWriteArrayList<>();
    private final ExecutorService callers = Executors.newSingleThreadExecutor();

    @AfterEach
    void stopCallers() {
        callers.shutdownNow();
    }

    @Override
    protected boolean withBus() {
        return true;
    }

    @Override
    protected void configureDiscuss(AgentProperties.Discuss discuss) {
        when(chatService.simpleLlmCallWithTokens(any(), anyString())).thenAnswer(call -> {
            String prompt = call.getArgument(1);
            if (!prompt.contains("Discussion thread")) {
                return new ChatService.SimpleLlmResult(selection, 100, 20);
            }
            synthesisInputs.add(prompt);
            if (reply == null) {
                throw new IllegalStateException("the model call failed");
            }
            return new ChatService.SimpleLlmResult(reply, 100, 20);
        });
    }

    private OrchestrateResult ask(String metrics, String workloads, String analyst) throws Exception {
        selection = SELECT_TWO;
        build(false);
        var asked = callers.submit(() -> orchestrator.orchestrate(QUESTION, "conv", "crew", null, 0));
        await(() -> eventLog.types().contains("phase_entered"), "the thread did not start");
        String thread = eventLog.events().get(0).threadId();
        advanceThroughAdvisory(thread);
        send(thread, METRICS, AGREE, metrics, null);
        send(thread, WORKLOADS, AGREE, workloads, null);
        settle(thread, EVALUATION_TO_REVIEW);
        if (analyst != null) {
            send(thread, ANALYST, AGREE, analyst, null);
            settle(thread, REVIEW_TO_SYNTHESIS);
        }
        return asked.get(20, TimeUnit.SECONDS);
    }

    private String outcomeOnTheBus() {
        return publishedOfType(SYNTHESIS).get(0).body().path("metadata").path(OUTCOME).asText();
    }

    private String loggedOutcome(String thread) {
        return forThread(thread).stream().filter(e -> e.type().equals("synthesis_done"))
                .findFirst().orElseThrow().data().path(OUTCOME).asText();
    }

    @ParameterizedTest
    @ValueSource(strings = {SYNTHESIZE_MARKER, "[CONVENE agents=[a]] {\"x\":1}", "[SYNTHESIZE]\n[CONVENE agents=[a]]",
            "```\n[SYNTHESIZE]\n```", "  \n "})
    void aProtocolOnlySynthesisIsNeverPublished(String synthesis) throws Exception {
        reply = synthesis;

        var result = ask(FINDING, FINDING, FINDING);

        assertFalse(result.response().contains(SYNTHESIZE_MARKER), result.response());
        assertFalse(result.response().contains("[CONVENE"), result.response());
        assertTrue(result.response().contains(FINDING), result.response());
        assertEquals(NO_ANSWER, outcomeOnTheBus());
        assertEquals(NO_ANSWER, loggedOutcome(result.threadId()));
        assertEquals(1, synthesisInputs.size(), "no second synthesis call");
    }

    @Test
    void aSynthesisThatIsOnlyToolCallMarkupIsNeverPublished() throws Exception {
        reply = TOOL_CALL_AS_TEXT;

        var result = ask(FINDING, FINDING, FINDING);

        assertTrue(result.response().startsWith(DiscussionFacts.noAnswerText(QUESTION)), result.response());
        assertFalse(result.response().contains("tool_call"), result.response());
        assertEquals(NO_ANSWER, outcomeOnTheBus());
        assertEquals(NO_ANSWER, loggedOutcome(result.threadId()));
        assertEquals(1, synthesisInputs.size(), "no second synthesis call");
    }

    @Test
    void contributionsThatAreOnlyToolCallMarkupAreNoFindings() throws Exception {
        var result = ask(TOOL_CALL_AS_TEXT, TOOL_CALL_AS_TEXT, TOOL_CALL_AS_TEXT);

        assertTrue(synthesisInputs.isEmpty(), () -> "synthesis ran: " + synthesisInputs);
        assertEquals(DiscussionFacts.noAnswerText(QUESTION), result.response());
    }

    @Test
    void theAnswerIsPublishedWithoutTheProtocolLinesItOpensWith() throws Exception {
        reply = "[DECISION from coordinator]\nsignal=AGREE\nThere are 11 pods.";

        var result = ask(FINDING, FINDING, FINDING);

        assertEquals("There are 11 pods.", result.response());
        assertEquals("There are 11 pods.", publishedOfType(SYNTHESIS).get(0).body().path("content").asText());
    }

    @Test
    void aProtocolLineFollowedByProseIsPublishedAsTheAnswer() throws Exception {
        reply = "[SYNTHESIZE]\nThere are 11 pods.";

        var result = ask(FINDING, FINDING, FINDING);

        assertEquals("There are 11 pods.", result.response());
        assertTrue(publishedOfType(SYNTHESIS).get(0).body().path("metadata").path(OUTCOME).isMissingNode());
    }

    @ParameterizedTest
    @ValueSource(strings = {"", CALL_LIST, SYNTHESIZE_MARKER})
    void whenNoContributionHasAFindingThereIsNoSynthesisCall(String contribution) throws Exception {
        var result = ask(contribution, contribution, contribution);

        assertTrue(synthesisInputs.isEmpty(), () -> "synthesis ran: " + synthesisInputs);
        assertEquals(DiscussionFacts.noAnswerText(QUESTION), result.response());
        assertEquals(NO_ANSWER, outcomeOnTheBus());
    }

    @Test
    void oneContributionWithFindingsRunsSynthesisWhichIsToldOfTheOther() throws Exception {
        ask(CALL_LIST, FINDING, FINDING);

        assertEquals(1, synthesisInputs.size());
        String input = synthesisInputs.get(0);
        assertEquals(1, input.split("Responded without findings\\.", -1).length - 1, input);
        assertTrue(input.indexOf("Responded without findings.") > input.indexOf(METRICS), input);
    }

    @Test
    void toolsThatReturnedNothingCloseAsNoDataAndTheMessageSaysNotAnswered() throws Exception {
        String emptyCall = ai.kubemoot.agent.chat.CallManifest.CALL_PREFIX
                + "a/001-x tool=x args={} type=text/plain bytes=0 rows=unknown error=false]\n"
                + ai.kubemoot.agent.chat.CallManifest.emptyResultText();

        var result = ask(emptyCall, emptyCall, emptyCall);

        assertTrue(synthesisInputs.isEmpty(), () -> "synthesis ran: " + synthesisInputs);
        assertEquals(NO_ANSWER, outcomeOnTheBus());
        assertEquals("no_data", loggedOutcome(result.threadId()));
    }

    @Test
    void theNoAnswerTextNamesNoAgentAndSaysAWayAround() {
        String text = DiscussionFacts.noAnswerText(QUESTION);

        assertTrue(text.contains(QUESTION), text);
        assertTrue(text.contains("Ask a narrower question"), text);
        assertFalse(text.toLowerCase(java.util.Locale.ROOT).matches("(?s).*\\b(agent|moot|crew)s?\\b.*"), text);
    }

    @Test
    void aDirectAnswerThatIsOnlyAMarkerIsNotPublished() throws Exception {
        selection = "{\"selected\":[],\"answer\":\"" + SYNTHESIZE_MARKER + "\",\"technologies\":[]}";
        var asked = callers.submit(() -> orchestrator.orchestrate(QUESTION, "conv", "crew", null, 0));
        await(() -> eventLog.types().contains("phase_entered"), "the thread did not start");
        orchestrator.checkThreadTransition(orchestrator.threadForTest(eventLog.events().get(0).threadId()),
                java.time.Instant.now());

        var result = asked.get(20, TimeUnit.SECONDS);

        assertEquals(DiscussionFacts.noAnswerText(QUESTION), result.response());
        assertEquals(NO_ANSWER, outcomeOnTheBus());
    }

    @Test
    void aMarkerAsOnlyFindingIsNeverShownWhenSynthesisGivesNothing() {
        var source = StoredResults.Source.empty();
        var findings = java.util.Map.of(METRICS, SYNTHESIZE_MARKER);

        assertFalse(FallbackFindings.holdsAny(findings, source));
        assertFalse(FallbackFindings.render(findings, source).contains(SYNTHESIZE_MARKER));
    }

    private String startStandingAside() throws Exception {
        selection = SELECT_TWO;
        build(false);
        callers.submit(() -> orchestrator.orchestrate(QUESTION, "conv", "crew", null, 0));
        await(() -> eventLog.types().contains("phase_entered"), "the thread did not start");
        String thread = eventLog.events().get(0).threadId();
        advanceThroughAdvisory(thread);
        send(thread, METRICS, "stand_aside", "", null);
        send(thread, WORKLOADS, "stand_aside", "", null);
        return thread;
    }

    private void assertClosedAsNotAnswered(String thread) throws Exception {
        await(() -> !publishedOfType(SYNTHESIS).isEmpty(), "no answer: " + timeline);
        String content = publishedOfType(SYNTHESIS).get(0).body().path("content").asText();
        assertTrue(content.contains("Ask a narrower question"), content);
        assertFalse(content.toLowerCase(java.util.Locale.ROOT).contains("agent"), content);
        assertEquals(NO_ANSWER, outcomeOnTheBus());
        assertEquals(NO_ANSWER, loggedOutcome(thread));
    }

    @Test
    void aFailedSynthesisWithNothingFoundClosesAsNotAnswered() throws Exception {
        reply = null;
        String thread = startStandingAside();
        settle(thread, EVALUATION_TO_REVIEW);
        send(thread, ANALYST, "stand_aside", "", null);
        settle(thread, REVIEW_TO_SYNTHESIS);

        assertClosedAsNotAnswered(thread);
    }

    @Test
    void theCeilingWithNothingFoundClosesAsNotAnswered() throws Exception {
        String thread = startStandingAside();
        orchestrator.forceCloseIfOverCeiling(orchestrator.threadForTest(thread),
                java.time.Instant.now().plusSeconds(100_000));

        assertClosedAsNotAnswered(thread);
    }

    @Test
    void aCloseForNoDataSaysSoBesideTheMark() throws Exception {
        String emptyCall = ai.kubemoot.agent.chat.CallManifest.CALL_PREFIX
                + "a/001-x tool=x args={} type=text/plain bytes=0 rows=unknown error=false]\n"
                + ai.kubemoot.agent.chat.CallManifest.emptyResultText();

        ask(emptyCall, emptyCall, emptyCall);

        assertTrue(publishedOfType(SYNTHESIS).get(0).body().path("metadata").path("noData").asBoolean());
    }

    @ParameterizedTest
    @ValueSource(strings = {"failed", "refused", "unavailable"})
    void aCallToAnotherCrewWithoutAnAnswerIsNoFinding(String peerOutcome) throws Exception {
        askWithPeerAnswer(peerOutcome);

        assertTrue(synthesisInputs.isEmpty(), () -> "synthesis ran: " + synthesisInputs);
    }

    @Test
    void anAnswerFromAnotherCrewIsAFinding() throws Exception {
        askWithPeerAnswer("settled");

        assertEquals(1, synthesisInputs.size());
    }

    private void askWithPeerAnswer(String peerOutcome) throws Exception {
        selection = SELECT_TWO;
        build(false);
        var asked = callers.submit(() -> orchestrator.orchestrate(QUESTION, "conv", "crew", null, 0));
        await(() -> eventLog.types().contains("phase_entered"), "the thread did not start");
        String thread = eventLog.events().get(0).threadId();
        advanceThroughAdvisory(thread);
        send(thread, "discussion-gateway", "peer_answer", "From the other crew.",
                "{\"requestId\":\"r1\",\"peerOutcome\":\"" + peerOutcome + "\"}");
        send(thread, METRICS, AGREE, CALL_LIST, null);
        send(thread, WORKLOADS, AGREE, CALL_LIST, null);
        settle(thread, EVALUATION_TO_REVIEW);
        send(thread, ANALYST, AGREE, CALL_LIST, null);
        settle(thread, REVIEW_TO_SYNTHESIS);
        asked.get(20, TimeUnit.SECONDS);
    }


    @Test
    void aWaitAfterStandAsidesClosesAsNotAnswered() throws Exception {
        reply = "WAIT";
        String thread = startStandingAside();
        settle(thread, EVALUATION_TO_REVIEW);
        send(thread, ANALYST, "stand_aside", "", null);
        settle(thread, REVIEW_TO_SYNTHESIS);

        assertClosedAsNotAnswered(thread);
    }

    @ParameterizedTest
    @ValueSource(strings = {"capacity", "infrastructure", "no_data", NO_ANSWER})
    void everyCloseThatOnlySaysWhyIsNotAnswered(String outcome) {
        assertTrue(CoordinatorWire.isUnanswered(outcome), outcome);
    }

    @ParameterizedTest
    @ValueSource(strings = {"synthesized", "fallback", "ceiling", "direct"})
    void aCloseThatCarriesAnAnswerIsNotMarked(String outcome) {
        assertFalse(CoordinatorWire.isUnanswered(outcome), outcome);
    }

    @Test
    void theReasonsAnAskerReadsNameNoAgentOrCrew() {
        var texts = new java.util.ArrayList<String>();
        texts.add(DiscussionOrchestrator.ACCELERATOR_BUSY_MESSAGE);
        texts.add(DiscussionOrchestrator.PROMPT_TOO_LARGE_MESSAGE);
        texts.add(new ai.kubemoot.agent.modelserver.BudgetExhaustedException("tokens", 60, 60, "2026-12-14T18:00:00Z").answer());
        for (var cause : FailureCause.values()) {
            texts.add(cause.answer());
        }

        for (String text : texts) {
            assertFalse(text.toLowerCase(java.util.Locale.ROOT).matches("(?s).*\\b(agent|moot|crew|tooler)s?\\b.*"), text);
        }
    }

}
