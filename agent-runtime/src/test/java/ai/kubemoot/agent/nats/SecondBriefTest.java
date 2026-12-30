package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.chat.ChatService;
import ai.kubemoot.agent.chat.OfferedTool;
import ai.kubemoot.agent.config.AgentProperties;
import dev.langchain4j.agent.tool.ToolExecutionRequest;
import org.junit.jupiter.api.Test;

import java.time.Instant;
import java.util.ArrayList;
import java.util.Collections;
import java.util.List;
import java.util.Optional;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.ArgumentMatchers.anyString;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.when;

/**
 * The second brief: the synthesis call may ask agents to gather once more; the thread goes back to
 * EVALUATING for them alone and then synthesizes without the tool.
 */
class SecondBriefTest extends ResumeRestartHarness {

    private static final String T = THREAD;
    private static final String METRICS = "k8s-metrics";
    private static final String WORKLOADS = "k8s-workloads";
    private static final String STORAGE = "k8s-storage";
    private static final String ANALYST = "k8s-analyst";
    private static final String STRANGER = "nobody";
    private static final String AGREE = "agree";
    private static final String QUESTION = "How many pods run?";
    private static final String META = "{\"crew\":\"crew\",\"namespace\":\"ns\"}";
    private static final String FINAL_ANSWER = "Eleven pods.";
    private static final String CONTEXT_LINE = "Second brief to " + METRICS;

    private final List<List<String>> offers = Collections.synchronizedList(new ArrayList<>());
    private final List<Optional<String>> refusals = Collections.synchronizedList(new ArrayList<>());
    private final List<String> plainSyntheses = Collections.synchronizedList(new ArrayList<>());
    private volatile Optional<Integer> maxRounds = Optional.of(1);
    private volatile List<String> asked = List.of(METRICS);
    private volatile Runnable duringSynthesis = () -> { };
    private volatile boolean offeringFails;
    private volatile boolean secondSynthesisFails;

    @Override
    protected String resumesJson() {
        return "[{\"name\":\"" + METRICS + "\",\"description\":\"Metrics\"},"
                + "{\"name\":\"" + WORKLOADS + "\",\"role\":\"tooler\",\"description\":\"Workloads\"},"
                + "{\"name\":\"" + STORAGE + "\",\"description\":\"Storage\"},"
                + "{\"name\":\"" + ANALYST + "\",\"role\":\"analyst\",\"description\":\"Checks\"}]";
    }

    @Override
    protected void configureDiscuss(AgentProperties.Discuss discuss) {
        when(discuss.secondBriefMaxRounds()).thenReturn(maxRounds);
        when(chatService.simpleLlmCallOffering(any(), anyString(), any())).thenAnswer(call -> {
            OfferedTool tool = call.getArgument(2);
            offers.add(List.of(call.getArgument(1), tool.spec().description()));
            duringSynthesis.run();
            if (offeringFails) {
                throw new IllegalStateException("the follow-up request failed");
            }
            if (asked.isEmpty()) {
                return new ChatService.SimpleLlmResult(FINAL_ANSWER, 100, 20);
            }
            var refusal = tool.take(List.of(request(asked)));
            refusals.add(refusal);
            return new ChatService.SimpleLlmResult(refusal.isPresent() ? FINAL_ANSWER : "", 100, 20);
        });
        when(chatService.simpleLlmCallWithTokens(any(), anyString())).thenAnswer(call -> {
            String prompt = call.getArgument(1);
            if (prompt.contains("Discussion thread")) {
                plainSyntheses.add(prompt);
                if (secondSynthesisFails) {
                    throw new IllegalStateException("the model call failed");
                }
                return new ChatService.SimpleLlmResult(FINAL_ANSWER, 30, 7);
            }
            return new ChatService.SimpleLlmResult(selection, 100, 20);
        });
    }

    private static ToolExecutionRequest request(List<String> agents) {
        var asks = agents.stream()
                .map(a -> "{\"agent\":\"" + a + "\",\"task\":\"count the pods\",\"shown\":\"zero\","
                        + "\"missing\":\"the field read\"}")
                .toList();
        return ToolExecutionRequest.builder().id("c").name(SecondBriefTool.NAME)
                .arguments("{\"asks\":[" + String.join(",", asks) + "]}").build();
    }

    private DiscussionOrchestrator.ThreadState state() {
        return orchestrator.threadForTest(T);
    }

    private void start() throws Exception {
        build(false);
        selection = SELECT_TWO;
        send(T, "human", "thread_start", QUESTION, META);
        advanceThroughAdvisory(T);
    }

    /** Both convened agents report and the phase settles, so the synthesis call is made. */
    private void firstRound() throws Exception {
        start();
        send(T, METRICS, AGREE, "zero pods", null);
        send(T, WORKLOADS, AGREE, "three nodes", null);
        sweepNow();
    }

    /** Settles the phase; a settled evaluation is reviewed by the analyst first, as in every panel round. */
    private void sweepNow() throws InterruptedException {
        sweep(60);
        quiesce();
        if (state() != null && state().phase == DiscussionOrchestrator.Phase.REVIEW) {
            try {
                send(T, ANALYST, AGREE, "the findings hold", null);
            } catch (Exception e) {
                throw new IllegalStateException(e);
            }
            sweep(60);
            quiesce();
        }
    }

    private List<Published> briefs() {
        return publishedOfType(SecondBrief.MSG_SECOND_BRIEF);
    }

    private static String recipient(Published brief) {
        return brief.body().path("metadata").path("innerCircle").get(0).asText();
    }

    private List<CoordinatorEvent> events(String type) {
        return forThread(T).stream().filter(e -> e.type().equals(type)).toList();
    }

    private String answer() {
        return publishedOfType("synthesis").getLast().body().path("content").asText();
    }

    @Test
    void aCallOfTheToolGathersAgainAndTheSecondSynthesisCarriesNoTool() throws Exception {
        firstRound();

        assertEquals(DiscussionOrchestrator.Phase.EVALUATING, state().phase);
        assertEquals(List.of(METRICS), briefs().stream().map(SecondBriefTest::recipient).toList());
        String brief = briefs().getFirst().body().path("content").asText();
        assertTrue(brief.contains(QUESTION) && brief.contains("count the pods") && brief.contains("the field read"),
                brief);
        assertTrue(publishedOfType("synthesis").isEmpty(), "nothing is answered yet");
        var event = events(CoordinatorEvent.BRIEFED_AGAIN).getFirst();
        assertEquals(METRICS, event.data().path("asks").get(0).path("agent").asText());
        BusContractTest.assertEventConforms(event);
        BusContractTest.assertMessageConforms(briefs().getFirst().body());
        assertTrue(timeline.indexOf("event:" + CoordinatorEvent.BRIEFED_AGAIN)
                < timeline.indexOf("bus:" + SecondBrief.MSG_SECOND_BRIEF), "logged before sent: " + timeline);

        send(T, METRICS, AGREE, "eleven pods, read from the right field", null);
        sweepNow();

        assertEquals(DiscussionOrchestrator.Phase.CLOSED, state().phase);
        assertEquals(FINAL_ANSWER, answer());
        assertEquals(1, offers.size());
        String prompt = plainSyntheses.getFirst();
        assertTrue(prompt.contains("zero pods") && prompt.contains("eleven pods, read from the right field"),
                "the reports stand side by side: " + prompt);
        assertTrue(prompt.contains(CONTEXT_LINE) && prompt.contains("governs that part"), prompt);
        assertEquals(130, state().synthesisInputTokens, "both synthesis calls are counted");
        var close = publishedOfType("thread_close").getFirst().body().path("metadata").path("secondBrief");
        assertEquals(1, close.path("asked").asInt());
        assertEquals(1, close.path("reported").asInt());
    }

    @Test
    void earlierAgreesDoNotSettleTheSecondGathering() throws Exception {
        firstRound();

        sweepNow();
        sweepNow();

        assertEquals(DiscussionOrchestrator.Phase.EVALUATING, state().phase);
        assertTrue(plainSyntheses.isEmpty());
    }

    @Test
    void severalAgentsAreAskedAtOnceAndOneThatWasNotConvenedMayBeAsked() throws Exception {
        asked = List.of(METRICS, STORAGE);

        firstRound();

        assertEquals(List.of(METRICS, STORAGE), briefs().stream().map(SecondBriefTest::recipient).toList());
        send(T, METRICS, AGREE, "eleven", null);
        sweepNow();
        assertEquals(DiscussionOrchestrator.Phase.EVALUATING, state().phase, "the other agent is still awaited");
        send(T, STORAGE, "stand_aside", "not my lane", null);
        sweepNow();
        assertEquals(DiscussionOrchestrator.Phase.CLOSED, state().phase);
        assertTrue(plainSyntheses.getFirst().contains("did not complete"), plainSyntheses.getFirst());
    }

    @Test
    void anAgentThatFailsItsSecondBriefLeavesThePartUnknown() throws Exception {
        firstRound();

        send(T, METRICS, "failure", "the program failed", null);
        sweepNow();

        assertEquals(FINAL_ANSWER, answer().lines().findFirst().orElse(""));
        String prompt = plainSyntheses.getFirst();
        assertTrue(prompt.contains("did not complete") && prompt.contains("zero pods"), prompt);
    }

    @Test
    void anAgentThatMissesItsDeadlineEndsTheSecondGathering() throws Exception {
        firstRound();

        state().pendingEvaluations.put(METRICS, 0L);
        sweepNow();
        sweepNow();

        assertEquals(DiscussionOrchestrator.Phase.CLOSED, state().phase);
        assertTrue(plainSyntheses.getFirst().contains("did not complete"), plainSyntheses.getFirst());
    }

    @Test
    void analystsAndUnknownNamesAreRefusedInsideTheCallAndNothingIsSpent() throws Exception {
        asked = List.of(STRANGER, ANALYST);

        firstRound();

        assertTrue(refusals.getFirst().orElse("").contains("nothing was asked"), refusals.toString());
        assertTrue(briefs().isEmpty());
        assertTrue(events(CoordinatorEvent.BRIEFED_AGAIN).isEmpty());
        assertEquals(DiscussionOrchestrator.Phase.CLOSED, state().phase);
    }

    @Test
    void anAnswerWithoutACallClosesAsBefore() throws Exception {
        asked = List.of();

        firstRound();

        assertEquals(DiscussionOrchestrator.Phase.CLOSED, state().phase);
        assertEquals(FINAL_ANSWER, answer());
        assertTrue(briefs().isEmpty());
        assertTrue(publishedOfType("thread_close").getFirst().body().path("metadata").path("secondBrief")
                .isMissingNode());
    }

    @Test
    void withoutTheSettingNoToolIsOffered() throws Exception {
        for (Optional<Integer> off : List.of(Optional.<Integer>empty(), Optional.of(0))) {
            maxRounds = off;
            published.clear();
            plainSyntheses.clear();

            firstRound();

            assertTrue(offers.isEmpty());
            assertEquals(1, plainSyntheses.size());
            assertFalse(plainSyntheses.getFirst().contains("Second brief to"));
            assertEquals(FINAL_ANSWER, answer());
        }
    }

    @Test
    void aReplyThatReopensTheThreadHasASecondBriefOfItsOwn() throws Exception {
        firstRound();
        send(T, METRICS, AGREE, "eleven", null);
        sweepNow();

        send(T, "human", "reply", "And how many nodes?", null);

        assertFalse(state().secondBrief.taken());
        send(T, METRICS, AGREE, "zero nodes", null);
        send(T, WORKLOADS, AGREE, "zero", null);
        sweepNow();
        assertEquals(2, offers.size());
    }

    @Test
    void aRestartedCoordinatorSendsTheBriefAgainAndOffersNoSecondOne() throws Exception {
        var script = List.<Step>of(
                new Send("human", "thread_start", QUESTION, META),
                new Sweep(0),
                new Send(METRICS, AGREE, "zero pods", null),
                new Send(WORKLOADS, AGREE, "three nodes", null),
                new Sweep(60),
                new Send(ANALYST, AGREE, "the findings hold", null),
                new Sweep(60),
                new Send(METRICS, AGREE, "eleven pods", null),
                new Sweep(60),
                new Send(ANALYST, AGREE, "the findings hold", null),
                new Sweep(60));
        var recorded = recordRun(script, false, SELECT_TWO);
        String sentId = recorded.publishes().stream()
                .filter(m -> m.type().equals(SecondBrief.MSG_SECOND_BRIEF)).findFirst().orElseThrow().messageId();
        int written = 1 + recorded.events().stream().map(CoordinatorEvent::type).toList()
                .indexOf(CoordinatorEvent.BRIEFED_AGAIN);

        for (boolean sent : new boolean[] {false, true}) {
            offers.clear();
            var restarted = restartAfter(recorded, written, sent, false, SELECT_TWO);

            assertEquals(recorded.outcome(), restarted.outcome());
            assertTrue(offers.isEmpty(), "the bound stays spent after the restart");
            assertEquals(java.util.Set.of(sentId), idsOf(restarted.allPublishes(), SecondBrief.MSG_SECOND_BRIEF));
            assertTrue(publishedOfType("advisory_ready").isEmpty(), "no advisory goes out again");
        }
    }

    @Test
    void theLogRebuildsWhatTheCoordinatorHeld() throws Exception {
        firstRound();
        send(T, METRICS, AGREE, "eleven", null);

        var rebuilt = CoordinatorStateReducer.reduce(forThread(T));

        assertTrue(rebuilt.secondBrief.taken());
        assertTrue(rebuilt.secondBrief.reported(METRICS));
        assertEquals(List.of(), rebuilt.view().withoutDeadlines()
                .differences(ThreadView.of(state()).withoutDeadlines()));
    }

    private static final String GATHER_AGAIN = "gather once more";
    private static final String FIRST_FINDING = "zero pods";
    private static final String LATER_FINDING = "eleven pods";

    private static void assertBoth(String text) {
        assertTrue(text.contains(FIRST_FINDING) && text.contains(LATER_FINDING), "both reports stand: " + text);
    }

    @Test
    void aCallThatArrivesAfterTheCeilingClosedTheThreadIsDropped() throws Exception {
        duringSynthesis = () -> orchestrator.forceCloseIfOverCeiling(state(), Instant.now().plusSeconds(1_000_000));

        firstRound();

        assertEquals(DiscussionOrchestrator.Phase.CLOSED, state().phase);
        assertTrue(events(CoordinatorEvent.BRIEFED_AGAIN).isEmpty());
        assertTrue(briefs().isEmpty());
        assertEquals(1, idsOf(published, "synthesis").size(), "one answer");
        assertEquals("thread_closed", forThread(T).getLast().type(), "nothing follows the close");
    }

    @Test
    void aStopDuringTheSynthesisCallDropsTheToolCallThatFollows() throws Exception {
        duringSynthesis = () -> orchestrator.handleStopRequest(state(), T, "human");

        try (var logs = new ai.kubemoot.agent.logging.LogCapture()) {
            firstRound();

            assertTrue(logs.text().contains("a second brief was dropped"), logs.text());
        }
        assertEquals(DiscussionOrchestrator.Phase.CLOSED, state().phase);
        assertFalse(state().secondBrief.taken());
        assertTrue(briefs().isEmpty());
        assertTrue(events(CoordinatorEvent.BRIEFED_AGAIN).isEmpty());
        assertEquals(1, idsOf(published, "synthesis").size(), "one answer");
    }

    @Test
    void theSweepStillHoldingItsTransitionDoesNotDelayTheSecondGathering() throws Exception {
        duringSynthesis = () -> state().transitioning.set(true);

        firstRound();

        assertEquals(1, briefs().size());
        assertEquals(DiscussionOrchestrator.Phase.EVALUATING, state().phase);
    }

    @Test
    void theSecondGatheringIsClaimedOnlyByAThreadThatStillSynthesizes() {
        var stopped = synthesizing();
        stopped.stopped = true;
        var closing = synthesizing();
        closing.closeWait.set(mock(OutageBackoff.Wait.class));
        var left = synthesizing();
        left.phase = DiscussionOrchestrator.Phase.CLOSED;

        for (var thread : List.of(stopped, closing, left)) {
            var before = thread.phase;
            assertFalse(thread.claimSecondGathering(() -> {
                throw new IllegalStateException("nothing is prepared for a refused claim");
            }));
            assertEquals(before, thread.phase);
        }
        var free = synthesizing();
        assertFalse(free.claimSecondGathering(() -> false), "the bound is spent");
        assertEquals(DiscussionOrchestrator.Phase.SYNTHESIZING, free.phase);
        assertTrue(free.claimSecondGathering(() -> true));
        assertEquals(DiscussionOrchestrator.Phase.EVALUATING, free.phase);
    }

    private static DiscussionOrchestrator.ThreadState synthesizing() {
        var thread = new DiscussionOrchestrator.ThreadState("claim");
        thread.phase = DiscussionOrchestrator.Phase.SYNTHESIZING;
        return thread;
    }

    @Test
    void withoutASecondBriefAFindingThatMatchesNoMessageIsReadAsItIs() {
        var thread = synthesizing();
        thread.messages.add(new DiscussionOrchestrator.MessageRecord(METRICS, AGREE, "zero", "general",
                Instant.now(), false, null));
        thread.agreeSignals.put(METRICS, FIRST_FINDING);

        assertEquals(FIRST_FINDING, DiscussionOrchestrator.agreedFindings(thread).get(METRICS));
        thread.secondBrief.claim(List.of(new SecondBriefState.Ask(METRICS, "t", "", "")), 0, 0);
        assertEquals("zero", DiscussionOrchestrator.agreedFindings(thread).get(METRICS));
    }

    @Test
    void aLongFirstReportLeavesRoomForTheSecondInTheReview() throws Exception {
        start();
        send(T, METRICS, AGREE, FIRST_FINDING + " " + "a".repeat(3000), null);
        send(T, WORKLOADS, AGREE, "three nodes", null);
        sweepNow();
        send(T, METRICS, AGREE, LATER_FINDING + " " + "b".repeat(3000), null);
        sweep(60);
        quiesce();

        assertBoth(publishedOfType("review_ready").getLast().body().path("content").asText());
    }

    @Test
    void aLongFirstReportLeavesRoomForTheSecondInTheAnswerWithoutAModel() throws Exception {
        secondSynthesisFails = true;
        start();
        send(T, METRICS, AGREE, FIRST_FINDING + " " + "a".repeat(5000), null);
        send(T, WORKLOADS, AGREE, "three nodes", null);
        sweepNow();
        send(T, METRICS, AGREE, LATER_FINDING + " " + "b".repeat(5000), null);
        sweepNow();

        assertBoth(answer());
        assertFalse(answer().contains("\u2063"), "the mark between the reports is not shown");
    }

    @Test
    void noAcceleratorInTheSecondGatheringStillSynthesizesWhatExists() throws Exception {
        firstRound();

        send(T, METRICS, "stand_aside", "no room", "{\"reason\":\"gpu-busy\",\"model\":\"qwen3:14b\"}");
        sweepNow();

        assertEquals(DiscussionOrchestrator.Phase.CLOSED, state().phase);
        assertEquals(FINAL_ANSWER, answer().lines().findFirst().orElse(""));
        assertTrue(plainSyntheses.getFirst().contains("did not complete"), plainSyntheses.getFirst());
    }

    @Test
    void theReviewOfTheSecondGatheringShowsBothReports() throws Exception {
        firstRound();
        send(T, METRICS, AGREE, LATER_FINDING, null);

        sweep(60);
        quiesce();

        assertBoth(publishedOfType("review_ready").getLast().body().path("content").asText());
    }

    @Test
    void theAnswerWithoutAModelHoldsBothReports() throws Exception {
        secondSynthesisFails = true;
        firstRound();
        send(T, METRICS, AGREE, LATER_FINDING, null);

        sweepNow();

        assertBoth(answer());
    }

    @Test
    void aFailedExchangeWithTheToolOfferedFallsBackToTheFindings() throws Exception {
        offeringFails = true;

        firstRound();

        assertEquals(DiscussionOrchestrator.Phase.CLOSED, state().phase);
        assertTrue(answer().contains(FIRST_FINDING), answer());
        assertTrue(briefs().isEmpty());
    }

    @Test
    void theWordsThatOfferASecondBriefReachTheModelOnlyWithTheTool() throws Exception {
        firstRound();
        send(T, METRICS, AGREE, LATER_FINDING, null);
        sweepNow();

        assertTrue(offers.getFirst().get(1).contains(GATHER_AGAIN.substring(1)), offers.getFirst().get(1));
        assertTrue(offers.getFirst().get(1).contains("what was shown and what is still missing"));
        assertNoOfferWords(plainSyntheses.getFirst());

        maxRounds = Optional.of(0);
        plainSyntheses.clear();
        published.clear();
        firstRound();
        assertNoOfferWords(plainSyntheses.getFirst());
    }

    private static void assertNoOfferWords(String prompt) {
        assertFalse(prompt.contains(SecondBriefTool.NAME) || prompt.contains("brief again")
                || prompt.contains("what was shown and what is still missing"), prompt);
    }

    @Test
    void theArchetypeFileAppendedToEverySynthesisSaysNothingOfASecondBrief() throws Exception {
        String words = java.nio.file.Files.readString(java.nio.file.Path.of(
                "../operator/chart/kubemoot-operator/archetypes/crew/panel/roles/coordinator/synthesis.md"));

        assertFalse(words.contains("brief"), words);
    }

    private List<Step> twoRounds(String... secondRound) {
        var steps = new ArrayList<Step>(List.of(
                new Send("human", "thread_start", QUESTION, META),
                new Sweep(0),
                new Send(METRICS, AGREE, FIRST_FINDING, null),
                new Send(WORKLOADS, AGREE, "three nodes", null),
                new Sweep(60),
                new Send(ANALYST, AGREE, "the findings hold", null),
                new Sweep(60)));
        for (String agent : secondRound) {
            steps.add(new Send(agent, AGREE, LATER_FINDING, null));
        }
        steps.add(new Sweep(60));
        steps.add(new Send(ANALYST, AGREE, "the findings hold", null));
        steps.add(new Sweep(60));
        return steps;
    }

    private static int writtenBefore(Recorded recorded, String type) {
        return recorded.events().stream().map(CoordinatorEvent::type).toList().indexOf(type);
    }

    private Restarted restartDuring(Recorded recorded, int written, boolean sent) throws Exception {
        offers.clear();
        plainSyntheses.clear();
        return restartAfter(recorded, written, sent, false, SELECT_TWO);
    }

    @Test
    void aRestartBeforeTheLogWasWrittenAsksOnceAgain() throws Exception {
        var recorded = recordRun(twoRounds(METRICS), false, SELECT_TWO);

        var restarted = restartDuring(recorded, writtenBefore(recorded, CoordinatorEvent.BRIEFED_AGAIN), false);

        assertEquals(recorded.outcome(), restarted.outcome());
        assertEquals(1, offers.size(), "the bound was not spent in the log");
        assertEquals(1, restarted.events().stream()
                .filter(e -> e.type().equals(CoordinatorEvent.BRIEFED_AGAIN)).count());
    }

    @Test
    void aRestartInTheMiddleOfTheSecondGatheringStillWaitsForTheOtherAgent() throws Exception {
        asked = List.of(METRICS, STORAGE);
        var recorded = recordRun(twoRounds(METRICS, STORAGE), false, SELECT_TWO);
        int briefed = writtenBefore(recorded, CoordinatorEvent.BRIEFED_AGAIN);
        var types = recorded.events().stream().map(CoordinatorEvent::type).toList();
        int firstReport = briefed + types.subList(briefed, types.size()).indexOf("signal_applied") + 1;

        var restarted = restartDuring(recorded, firstReport, true);

        assertEquals(recorded.outcome(), restarted.outcome());
        assertTrue(offers.isEmpty());
        assertBoth(plainSyntheses.getFirst());
    }

    @Test
    void aRestartAfterTheSecondReportKeepsBothReports() throws Exception {
        var recorded = recordRun(twoRounds(METRICS), false, SELECT_TWO);
        int briefed = writtenBefore(recorded, CoordinatorEvent.BRIEFED_AGAIN);
        var types = recorded.events().stream().map(CoordinatorEvent::type).toList();
        int report = briefed + types.subList(briefed, types.size()).indexOf("signal_applied") + 1;

        var restarted = restartDuring(recorded, report, true);

        assertEquals(recorded.outcome(), restarted.outcome());
        assertBoth(plainSyntheses.getFirst());
    }

    @Test
    void aBriefSentWithoutBeingLoggedIsSeenAndTheThreadIsNotResumed() throws Exception {
        var recorded = recordRun(twoRounds(METRICS), false, SELECT_TWO);
        published.clear();
        timeline.clear();
        build(false);
        eventLog.preload(recorded.subjects().get(0),
                recorded.events().subList(0, writtenBefore(recorded, CoordinatorEvent.BRIEFED_AGAIN)));
        String random = "{\"messageId\":\"" + java.util.UUID.randomUUID() + "\",\"threadId\":\"" + T
                + "\",\"agentName\":\"coordinator\",\"messageType\":\"second_brief\",\"content\":\"\","
                + "\"channel\":\"broadcast\",\"timestamp\":\"" + Instant.now() + "\"}";

        startResume(List.of(new TimedMessage(0, 1, "kubemoot.discuss.ns.crew.broadcast." + T, random)));

        assertEquals("unlogged", forThread(T).getLast().data().path("reason").asText());
    }
}
