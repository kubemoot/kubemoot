package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.chat.CallManifest;
import ai.kubemoot.agent.chat.ChatService;
import ai.kubemoot.agent.config.AgentProperties;
import ai.kubemoot.agent.nats.DiscussionOrchestrator.OrchestrateResult;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.TimeUnit;
import java.util.stream.Stream;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.params.ParameterizedTest;
import org.junit.jupiter.params.provider.MethodSource;
import org.junit.jupiter.params.provider.ValueSource;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.ArgumentMatchers.anyString;
import static org.mockito.Mockito.when;

/**
 * One answer text: what the asker gets, what conversation memory keeps and what goes on the bus
 * and into the log are the same, and none holds the runtime's own lines.
 */
class AnswerDeliveryTest extends CoordinatorThreadTestBase {

    private static final String CONVERSATION = "conv-1";
    private static final String ANSWER = "Eleven pods.";
    private static final String METRICS = "k8s-metrics";
    private static final String WORKLOADS = "k8s-workloads";
    private static final String ANALYST = "k8s-analyst";
    private static final String FINDING = "11 pods";
    private static final String QUESTION = "How many pods?";
    private static final String STARTED = "phase_entered";
    private static final String NOT_STARTED = "the thread did not start";
    private static final String FALLBACK_LEAD = "I could not write an answer to this question";
    private static final String QUOTED = "See [ERROR] in the log line \"[WARN] retry [3]\" and [the docs](http://x/y).";

    private volatile String synthesis = ANSWER;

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
            String text = prompt.contains("Discussion thread") ? synthesis : selection;
            return new ChatService.SimpleLlmResult(text, 100, 20);
        });
    }

    static Stream<String> runtimeLines() {
        String call = CallManifest.CALL_PREFIX + "ns/crew/t/a/001-x tool=x args={} bytes=1 rows=1 error=false]";
        String unstored = CallManifest.UNSTORED_CALL_PREFIX + "x args={} stored=no]";
        String stored = StoredResults.OPEN + "key=a/001-x tool=x type=t bytes=1 shown=1 complete=true]";
        return Stream.of(
                ThreadLabels.of("agree", WORKLOADS) + " ",
                ThreadLabels.of("contribution", METRICS) + "\n",
                ThreadLabels.of("concern", ANALYST) + " ",
                ThreadLabels.of("block", METRICS) + "\n",
                ThreadLabels.of("stand_aside", WORKLOADS) + "\n",
                ThreadLabels.of("failure", WORKLOADS) + " ",
                ThreadLabels.of("thread_start", METRICS) + "\n",
                ThreadLabels.of("synthesis", METRICS) + "\n",
                ThreadLabels.of("draft", METRICS) + "\n",
                ThreadLabels.earlierFinding(METRICS) + "\n",
                PeerAnswerLabel.coordinator() + "\n",
                CallManifest.HEADER_PREFIX + "agent=a calls=1 errors=0 prefix=p/]\n",
                call + "\n",
                unstored + "\n",
                CallManifest.NOT_STORED_PREFIX + "x args={} error=false]\n",
                CallManifest.noCallLine("k8s-metrics", 2) + "\n",
                CallManifest.RESULT_OPEN + "\nrows\n" + CallManifest.RESULT_CLOSE + "\n",
                CallManifest.FAILED_RESULT_OPEN + "\nboom\n" + CallManifest.RESULT_CLOSE + "\n",
                CallManifest.emptyResultText() + "\n",
                stored + "\n",
                StoredResults.CLOSE + "\n",
                SourcedClaims.CHECKED_OPEN + "\n",
                SourcedClaims.CHECKED_CLOSE + "\n");
    }

    /** Asks a question, lets two toolers and the analyst agree, and returns what the asker gets. */
    private OrchestrateResult askAndSettle() throws Exception {
        selection = SELECT_TWO;
        build(false);
        var asked = callers.submit(() -> orchestrator.orchestrate(QUESTION, CONVERSATION, "crew", null, 0));
        await(() -> eventLog.types().contains(STARTED), NOT_STARTED);
        String thread = eventLog.events().get(0).threadId();
        advanceThroughAdvisory(thread);
        send(thread, METRICS, "agree", FINDING, null);
        send(thread, WORKLOADS, "agree", FINDING, null);
        settle(thread, EVALUATION_TO_REVIEW);
        send(thread, ANALYST, "agree", FINDING, null);
        settle(thread, REVIEW_TO_SYNTHESIS);
        return asked.get(20, TimeUnit.SECONDS);
    }

    /** The answer, asserted to be the same for the asker, memory, the bus and the log. */
    private String theOneAnswer(OrchestrateResult result) {
        String asked = result.response();
        assertEquals(asked, orchestrator.buildConversationContext(CONVERSATION).get(0).get("response"), "memory");
        assertEquals(asked, publishedOfType("synthesis").get(0).body().path("content").asText(), "bus");
        assertEquals(asked, forThread(result.threadId()).stream().filter(e -> e.type().equals("synthesis_done"))
                .findFirst().orElseThrow().data().path("response").asText(), "log");
        return asked;
    }

    @ParameterizedTest
    @MethodSource("runtimeLines")
    void everyRuntimeLineIsGoneFromTheOneAnswer(String line) throws Exception {
        synthesis = line + ANSWER;

        assertEquals(ANSWER, theOneAnswer(askAndSettle()));
    }

    @Test
    void textWithSquareBracketsPassesUnchanged() throws Exception {
        synthesis = QUOTED;

        assertEquals(QUOTED, theOneAnswer(askAndSettle()));
    }

    @ParameterizedTest
    @ValueSource(strings = {"[RESPONSE from k8s-workloads]", "[SYNTHESIS]\n---\n", "   ", ""})
    void aSynthesisWithNothingLeftTakesTheEmptySynthesisPath(String reply) throws Exception {
        synthesis = reply;

        String answer = theOneAnswer(askAndSettle());

        assertTrue(answer.startsWith(FALLBACK_LEAD), answer);
    }

    @Test
    void aDirectAnswerIsCleanedTheSameWay() throws Exception {
        selection = "{\"selected\":[],\"answer\":\"[SYNTHESIS]\\nFour.\",\"technologies\":[]}";

        assertEquals("Four.", theOneAnswer(askDirectly()));
    }

    @Test
    void aDirectAnswerWithNothingLeftTakesTheEmptySynthesisPath() throws Exception {
        selection = "{\"selected\":[],\"answer\":\"[SYNTHESIS]\",\"technologies\":[]}";

        String answer = theOneAnswer(askDirectly());

        assertEquals(DiscussionFacts.noAnswerText("What is 2+2?"), answer);
    }

    private OrchestrateResult askDirectly() throws Exception {
        var asked = callers.submit(() -> orchestrator.orchestrate("What is 2+2?", CONVERSATION, "crew", null, 0));
        await(() -> eventLog.types().contains(STARTED), NOT_STARTED);
        orchestrator.checkThreadTransition(orchestrator.threadForTest(eventLog.events().get(0).threadId()),
                java.time.Instant.now());
        return asked.get(20, TimeUnit.SECONDS);
    }
}
