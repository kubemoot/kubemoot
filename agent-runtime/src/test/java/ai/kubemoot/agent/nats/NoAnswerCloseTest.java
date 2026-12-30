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
    private static final String METRICS = "k8s-metrics";
    private static final String WORKLOADS = "k8s-workloads";
    private static final String ANALYST = "k8s-analyst";
    private static final String AGREE = "agree";
    private static final String FINDING = "11 pods";
    private static final String CALL_LIST = "[NO CALL agent=a tools=2: none]";
    private static final String SYNTHESIS = "synthesis";
    private static final String OUTCOME = "outcome";
    private static final String NO_ANSWER = "no_answer";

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
    @ValueSource(strings = {"[SYNTHESIZE]", "[CONVENE agents=[a]] {\"x\":1}", "[SYNTHESIZE]\n[CONVENE agents=[a]]",
            "```\n[SYNTHESIZE]\n```", "  \n "})
    void aProtocolOnlySynthesisIsNeverPublished(String synthesis) throws Exception {
        reply = synthesis;

        var result = ask(FINDING, FINDING, FINDING);

        assertFalse(result.response().contains("[SYNTHESIZE]"), result.response());
        assertFalse(result.response().contains("[CONVENE"), result.response());
        assertTrue(result.response().contains(FINDING), result.response());
        assertEquals(NO_ANSWER, outcomeOnTheBus());
        assertEquals(NO_ANSWER, loggedOutcome(result.threadId()));
        assertEquals(1, synthesisInputs.size(), "no second synthesis call");
    }

    @Test
    void aProtocolLineFollowedByProseIsPublishedAsTheAnswer() throws Exception {
        reply = "[SYNTHESIZE]\nThere are 11 pods.";

        var result = ask(FINDING, FINDING, FINDING);

        assertEquals(reply, result.response());
        assertTrue(publishedOfType(SYNTHESIS).get(0).body().path("metadata").path(OUTCOME).isMissingNode());
    }

    @ParameterizedTest
    @ValueSource(strings = {"", CALL_LIST, "[SYNTHESIZE]"})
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
        selection = "{\"selected\":[],\"brief\":\"[SYNTHESIZE]\",\"technologies\":[]}";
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
        var findings = java.util.Map.of(METRICS, "[SYNTHESIZE]");

        assertFalse(FallbackFindings.holdsAny(findings, source));
        assertFalse(FallbackFindings.render(findings, source).contains("[SYNTHESIZE]"));
    }
}
