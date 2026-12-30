package ai.kubemoot.agent.nats;

import org.mockito.ArgumentCaptor;
import io.micrometer.core.instrument.simple.SimpleMeterRegistry;
import com.fasterxml.jackson.databind.ObjectMapper;
import ai.kubemoot.agent.signal.SignalTestKinds;
import ai.kubemoot.agent.signal.SignalCall;
import ai.kubemoot.agent.chat.ToolOutcome;
import ai.kubemoot.agent.chat.CallHeaders;
import ai.kubemoot.agent.chat.ChatService;
import ai.kubemoot.agent.chat.UnreadResult;
import ai.kubemoot.agent.config.AgentProperties;
import com.fasterxml.jackson.databind.JsonNode;
import io.nats.client.Connection;
import io.nats.client.ObjectStore;
import io.nats.client.api.ObjectInfo;
import io.nats.client.impl.Headers;
import org.junit.jupiter.api.Test;

import java.io.OutputStream;
import java.time.Instant;
import java.util.ArrayList;
import java.util.Collections;
import java.util.List;
import java.util.Set;
import java.util.Map;

import static org.mockito.Mockito.verify;
import static org.mockito.Mockito.atLeastOnce;
import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertNotEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.ArgumentMatchers.anyString;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.when;

/**
 * The reading round: once a phase has settled with stored results unread and an agent able to read
 * them, the coordinator decides who reads what, and the settlement waits for the readers.
 */
class ReadingRoundTest extends ResumeRestartHarness {

    private static final String T = "t-read";
    private static final String METRICS = "k8s-metrics";
    private static final String WORKLOADS = "k8s-workloads";
    private static final String ANALYST = "k8s-analyst";
    private static final String COMPUTE = "compute";
    private static final CrewScope SCOPE = CrewScope.of("ns", "crew");
    private static final String PODS = METRICS + "/001-pods_list";
    private static final String NODES = WORKLOADS + "/001-nodes_list";
    private static final String DECIDE = "Stored results the team has not been shown";

    private final List<String> decisionPrompts = Collections.synchronizedList(new ArrayList<>());
    private final List<String> synthesisPrompts = Collections.synchronizedList(new ArrayList<>());
    private volatile String decision = readings(task(COMPUTE, PODS));
    private volatile boolean readersInCrew = true;
    private volatile String synthesisText = "Eleven pods.";
    private volatile Runnable duringDecision = () -> { };

    @Override
    protected String resumesJson() {
        String reads = readersInCrew ? ",\"readsWorkspace\":true" : "";
        return "[{\"name\":\"" + METRICS + "\",\"description\":\"Metrics\",\"tools\":[]},"
                + "{\"name\":\"" + WORKLOADS + "\",\"description\":\"Workloads\",\"tools\":[]},"
                + "{\"name\":\"" + ANALYST + "\",\"role\":\"analyst\",\"description\":\"Checks\"" + reads + "},"
                + "{\"name\":\"" + COMPUTE + "\",\"description\":\"Reads stored results\"" + reads + "}]";
    }

    @Override
    protected void configureDiscuss(AgentProperties.Discuss discuss) {
        when(chatService.simpleLlmCallWithTokens(any(), anyString())).thenAnswer(call -> {
            String prompt = call.getArgument(1);
            if (prompt.contains(DECIDE)) {
                decisionPrompts.add(prompt);
                duringDecision.run();
                return new ChatService.SimpleLlmResult(decision, 10, 5);
            }
            if (prompt.contains("Discussion thread")) {
                synthesisPrompts.add(prompt);
                if (synthesisText == null) {
                    throw new IllegalStateException("the model call failed");
                }
                return new ChatService.SimpleLlmResult(synthesisText, 100, 20);
            }
            return new ChatService.SimpleLlmResult(selection, 100, 20);
        });
        when(chatService.simpleCallContextTokens()).thenReturn(java.util.OptionalLong.empty());
        storeCalls(natsProvider.getConnection());
    }

    /** The thread's stored results: the calls {@link #PODS} and {@link #NODES}, whichever thread asks. */
    private static void storeCalls(Connection conn) {
        try {
            var store = mock(ObjectStore.class);
            var infos = List.of(info(METRICS, "pods_list"), info(WORKLOADS, "nodes_list"));
            when(conn.objectStore(SCOPE.workspaceBucket())).thenReturn(store);
            when(store.getList()).thenReturn(infos);
            for (ObjectInfo info : infos) {
                String key = info.getObjectName();
                when(store.getInfo(key)).thenReturn(info);
            }
            when(store.get(anyString(), any(OutputStream.class))).thenReturn(infos.get(0));
        } catch (Exception e) {
            throw new IllegalStateException(e);
        }
    }

    private static ObjectInfo info(String agent, String tool) {
        var headers = new Headers();
        headers.put(CallHeaders.OPERATION_NAME, CallHeaders.OPERATION_EXECUTE_TOOL);
        headers.put(CallHeaders.TOOL_NAME, tool);
        headers.put(CallHeaders.AGENT_NAME, agent);
        var info = mock(ObjectInfo.class);
        String key = DiscussionArtifacts.callKey(SCOPE, T, agent, 1, tool);
        when(info.getObjectName()).thenReturn(key);
        when(info.getSize()).thenReturn(5000L);
        when(info.getHeaders()).thenReturn(headers);
        return info;
    }

    private static String task(String reader, String... keys) {
        return "{\"reader\":\"" + reader + "\",\"keys\":[\"" + String.join("\",\"", keys)
                + "\"],\"find\":\"the pod count\"}";
    }

    private static String readings(String... tasks) {
        return "{\"readings\":[" + String.join(",", tasks) + "]}";
    }

    private DiscussionOrchestrator.ThreadState state() {
        return orchestrator.threadForTest(T);
    }

    private static String unread(String key, String tool) {
        return "{\"" + UnreadResult.METADATA_KEY + "\":[{\"key\":\"" + key + "\",\"tool\":\"" + tool
                + "\",\"bytes\":5000,\"rows\":-1}]}";
    }

    /** Both toolers agree, each with a result nobody read, and the evaluation settles. */
    private void settleWithUnread() throws Exception {
        start();
        send(T, METRICS, "agree", "eleven pods, I think", unread(PODS, "pods_list"));
        send(T, WORKLOADS, "agree", "three nodes", unread(NODES, "nodes_list"));
        sweepNow();
    }

    private void start() throws Exception {
        selection = SELECT_TWO;
        send(T, "human", "thread_start", "How many pods run?", "{\"crew\":\"crew\",\"namespace\":\"ns\"}");
        advanceThroughAdvisory(T);
    }

    private void sweepNow() throws InterruptedException {
        orchestrator.checkThreadTransition(state(), Instant.now().plusSeconds(60));
        quiesce();
    }

    private List<Published> tasks() {
        return publishedOfType(ReadingRound.MSG_READING_TASK);
    }

    private static String taskId(Published task) {
        return task.body().path("metadata").path("reading").asText();
    }

    private static String readerOf(Published task) {
        return task.body().path("metadata").path("innerCircle").get(0).asText();
    }

    private void reply(Published task, String type, String... readKeys) throws Exception {
        String keys = readKeys.length == 0 ? "" : "\"" + String.join("\",\"", readKeys) + "\"";
        send(T, readerOf(task), type, "read it: 11 pods",
                "{\"reading\":\"" + taskId(task) + "\",\"readKeys\":[" + keys + "]}");
        quiesce();
    }

    private String synthesisPrompt() throws Exception {
        sweepNow();
        if (state().phase == DiscussionOrchestrator.Phase.REVIEW) {
            // the crew reviews once the readings are in
            send(T, ANALYST, "agree", "the findings hold", null);
            sweepNow();
        }
        await(() -> !synthesisPrompts.isEmpty(), "no synthesis: " + timeline);
        return synthesisPrompts.get(0);
    }

    private List<CoordinatorEvent> events(String type) {
        return forThread(T).stream().filter(e -> e.type().equals(type)).toList();
    }

    /** What a tooler posts when it agrees in two sentences and left an 8 KB result out of the discussion. */
    private static JsonNode agreeOfAToolerWithAnUnpostedResult() throws Exception {
        var conn = mock(Connection.class);
        var nats = mock(NatsConnectionProvider.class);
        when(nats.scope()).thenReturn(SCOPE);
        when(nats.getConnection()).thenReturn(conn);
        var subscriber = new DiscussionSubscriber(nats, mock(ChatService.class),
                new DiscussionMetrics(new SimpleMeterRegistry()),
                DiscussionSubscriberHelpersTest.stubProperties(METRICS, "general", null, false, SignalTestKinds.PANEL));
        var tools = new ToolOutcome(1, List.of(), List.of(new UnreadResult(PODS, "pods_list", 8020, -1)));
        var result = new ChatService.ChatResult("c", "The call returned 38 pods. I will report these rows.", "m", T,
                10, 5, "s", "", List.of(), List.of(), "[WORKSPACE agent=" + METRICS + " calls=1]", tools, "");

        subscriber.classifyAndPublishResult("subject", T, result, DiscussionSubscriber.SignalTiming.NONE, "static",
                new SignalCall("agree", "", "38 pods run", "all of them are Ready", ""));

        var payload = ArgumentCaptor.forClass(byte[].class);
        verify(conn, atLeastOnce()).publish(anyString(), payload.capture());
        return new ObjectMapper().readTree(payload.getValue());
    }

    @Test
    void aToolersAgreeOverAnUnpostedResultGetsTheReadingRoundAsked() throws Exception {
        var posted = agreeOfAToolerWithAnUnpostedResult();
        assertTrue(posted.path("content").asText().contains("Reason: all of them are Ready"), posted.toString());
        start();

        send(T, METRICS, "agree", posted.path("content").asText(), posted.path("metadata").toString());
        send(T, WORKLOADS, "agree", "three nodes", null);
        sweepNow();

        assertEquals(1, decisionPrompts.size());
        assertTrue(decisionPrompts.get(0).contains(PODS), decisionPrompts.get(0));
        assertEquals(COMPUTE, readerOf(tasks().get(0)));
    }

    @Test
    void aStatementAloneReachesTheSynthesisMarkedAsWithoutFindings() throws Exception {
        start();

        send(T, METRICS, "agree", "thirty eight pods run", "{\"signalStatement\":\"thirty eight pods run\"}");
        send(T, WORKLOADS, "agree", "three nodes", null);
        String prompt = synthesisPrompt();

        int statement = prompt.indexOf("thirty eight pods run");
        assertTrue(statement >= 0 && prompt.indexOf("Responded without findings.", statement) > statement, prompt);
    }

    @Test
    void aReaderIsAskedTheSettlementWaitsAndWhatItReadIsNoLongerNotRead() throws Exception {
        settleWithUnread();

        assertEquals(DiscussionOrchestrator.Phase.EVALUATING, state().phase, "the settlement waits");
        assertEquals(1, decisionPrompts.size());
        assertTrue(decisionPrompts.get(0).contains(PODS), decisionPrompts.get(0));
        assertTrue(decisionPrompts.get(0).contains(METRICS + "/*-pods_list"), "the group's pattern is offered");
        assertTrue(decisionPrompts.get(0).contains("- compute"), "the readers are listed from their resumes");
        assertFalse(decisionPrompts.get(0).contains("- k8s-metrics"), "an agent that cannot read is not offered");
        var task = tasks().get(0);
        assertEquals(COMPUTE, readerOf(task));
        String content = task.body().path("content").asText();
        assertTrue(content.contains("How many pods run?") && content.contains("the pod count")
                && content.contains(PODS), content);
        assertTrue(content.lines().allMatch(l -> l.startsWith(ReadingDecision.MARKER)), content);
        assertTrue(state().pendingEvaluations.containsKey(COMPUTE), "the reader is waited for");
        assertEquals(1, events("reading_decided").size());
        assertEquals(1, events("reading_sent").size());
        agreesNow(T, "the log and the live state agree while the reading is open");
        sweepNow();
        assertEquals(DiscussionOrchestrator.Phase.EVALUATING, state().phase);
        assertTrue(synthesisPrompts.isEmpty());
        BusContractTest.assertMessageConforms(task.body());

        reply(task, "agree", PODS);
        agreesNow(T, "the log and the live state agree after the reading");
        String prompt = synthesisPrompt();

        assertFalse(prompt.contains("from " + METRICS + ", tool pods_list"), "the read group is not listed: " + prompt);
        assertTrue(prompt.contains("from " + WORKLOADS + ", tool nodes_list"), "the other group stays: " + prompt);
        assertTrue(prompt.contains("eleven pods, I think") && prompt.contains("read it: 11 pods"),
                "both findings are in the thread");
        for (var event : forThread(T)) {
            BusContractTest.assertEventConforms(event);
        }
    }

    @Test
    void aReplyWithoutASuccessfulReadLeavesTheGroupNotRead() throws Exception {
        settleWithUnread();

        reply(tasks().get(0), "agree");

        assertTrue(synthesisPrompt().contains("from " + METRICS + ", tool pods_list"));
    }

    @Test
    void aPatternOrAFullKeyCountsAsARead() throws Exception {
        decision = readings(task(COMPUTE, METRICS + "/*-pods_list"), task(ANALYST, NODES));
        settleWithUnread();

        reply(tasks().get(0), "agree", METRICS + "/*-pods_list");
        reply(tasks().get(1), "agree", DiscussionArtifacts.callKey(SCOPE, T, WORKLOADS, 1, "nodes_list"));

        assertFalse(synthesisPrompt().contains("Not shown:"));
    }

    @Test
    void twoReadersWorkAtOnceAndAnAnalystIsAReader() throws Exception {
        decision = readings(task(COMPUTE, PODS), task(ANALYST, NODES));

        settleWithUnread();

        assertEquals(List.of(COMPUTE, ANALYST), tasks().stream().map(ReadingRoundTest::readerOf).toList());
        assertNotEquals(taskId(tasks().get(0)), taskId(tasks().get(1)));
        assertNotEquals(tasks().get(0).messageId(), tasks().get(1).messageId());
        reply(tasks().get(0), "agree", PODS);
        sweepNow();
        assertEquals(DiscussionOrchestrator.Phase.EVALUATING, state().phase, "one reading is still open");
        reply(tasks().get(1), "stand_aside");
        assertTrue(synthesisPrompt().contains("from " + WORKLOADS + ", tool nodes_list"));
    }

    @Test
    void twoTasksForOneReaderGoOutTogetherAndSettlementWaitsForBoth() throws Exception {
        decision = readings(task(COMPUTE, PODS), task(COMPUTE, NODES));
        settleWithUnread();

        assertEquals(2, tasks().size(), "one reader runs both at once");
        assertTrue(tasks().get(1).body().path("content").asText().contains(NODES));
        agreesNow(T, "the log holds both");
        assertEquals(2, CoordinatorStateReducer.reduce(forThread(T)).readings.sentTasks(COMPUTE).size());

        // the second answers first: each reply ends the task it names
        reply(tasks().get(1), "agree", NODES);
        agreesNow(T, "one is still open");
        assertEquals(List.of(taskId(tasks().get(0))), state().readings.sentTasks(COMPUTE));
        assertTrue(state().pendingEvaluations.containsKey(COMPUTE), "the reader is still awaited");
        sweepNow();
        assertEquals(DiscussionOrchestrator.Phase.EVALUATING, state().phase, "one reading is still open");
        reply(tasks().get(1), "agree", PODS);
        assertEquals(Set.of(NODES), state().readings.readKeys(), "a second reply to an ended task adds nothing");

        reply(tasks().get(0), "agree", PODS);
        assertFalse(synthesisPrompt().contains("Not shown:"));
    }

    @Test
    void aSignalOfARunningTaskMovesThatTasksDeadlineAlone() throws Exception {
        decision = readings(task(COMPUTE, PODS), task(COMPUTE, NODES));
        settleWithUnread();
        String first = taskId(tasks().get(0));
        String second = taskId(tasks().get(1));
        state().readings.dueBy(first, 1);
        state().readings.dueBy(second, 1);

        send(T, COMPUTE, "heartbeat", "working", "{\"readingRunning\":\"" + second + "\"}");

        assertEquals(List.of(first), state().readings.overdue(System.currentTimeMillis()).stream()
                .map(ReadingTask::id).toList());
        sweepNow();
        assertEquals(List.of(second), state().readings.sentTasks(COMPUTE), "the silent task alone is over");
        assertTrue(state().pendingEvaluations.containsKey(COMPUTE));
        assertTrue(state().failureSignals.containsKey(COMPUTE));
        // the log holds no heartbeats, so only the open tasks are compared
        assertEquals(List.of(second), CoordinatorStateReducer.reduce(forThread(T)).readings.sentTasks(COMPUTE));
        for (var event : forThread(T)) {
            BusContractTest.assertEventConforms(event);
        }
    }

    @Test
    void aSilentReaderEndsEveryTaskItWasSentAndTheRoundProceeds() throws Exception {
        decision = readings(task(COMPUTE, PODS), task(COMPUTE, NODES));
        settleWithUnread();
        state().pendingEvaluations.put(COMPUTE, 0L);
        tasks().forEach(t -> state().readings.dueBy(taskId(t), 0L));

        sweepNow();

        assertFalse(state().readings.inProgress());
        assertFalse(CoordinatorStateReducer.reduce(forThread(T)).readings.inProgress(), "replayed, both are over");
        assertTrue(synthesisPrompt().contains("from " + METRICS + ", tool pods_list"));
        for (var event : forThread(T)) {
            BusContractTest.assertEventConforms(event);
        }
    }

    @Test
    void aStopEndsEveryOpenTaskOfOneReader() throws Exception {
        decision = readings(task(COMPUTE, PODS), task(COMPUTE, NODES));
        settleWithUnread();

        send(T, "human", "stop_requested", "", null);
        reply(tasks().get(0), "agree", PODS);

        assertFalse(state().readings.inProgress());
        assertEquals(DiscussionOrchestrator.Phase.CLOSED, state().phase);
        assertEquals(2, tasks().size());
        assertEquals(Set.of(), state().readings.readKeys());
    }

    @Test
    void theCloseSaysWhatTheReadingRoundCameTo() throws Exception {
        decision = readings(task(COMPUTE, PODS), task(ANALYST, NODES));
        settleWithUnread();
        reply(tasks().get(0), "agree", PODS);
        reply(tasks().get(1), "stand_aside", NODES);
        synthesisPrompt();
        await(() -> !publishedOfType("thread_close").isEmpty(), "not closed: " + timeline);

        var close = publishedOfType("thread_close").get(0).body();
        var round = close.path("metadata").path("readingRound");
        assertEquals(2, round.path("tasks").asInt(), round.toString());
        assertEquals(2, round.path("readers").asInt());
        assertEquals(1, round.path("read").asInt());
        assertEquals(1, round.path("openedNothing").asInt());
        assertEquals(0, round.path("unread").asInt());
        assertTrue(round.path("seconds").asLong(-1) >= 0);
        BusContractTest.assertMessageConforms(close);
    }

    @Test
    void aRoundCutShortIsStillCountedOnTheClose() throws Exception {
        settleWithUnread();

        send(T, "human", "stop_requested", "", null);

        var round = publishedOfType("thread_close").get(0).body().path("metadata").path("readingRound");
        assertEquals(1, round.path("tasks").asInt(), round.toString());
        assertEquals(2, round.path("unread").asInt());
    }

    @Test
    void theReceiptHoldsTheDecisionCallUnderItsOwnPhase() throws Exception {
        var use = new ai.kubemoot.agent.chat.ModelUse("qwen", "vllm",
                new ai.kubemoot.agent.modelserver.PlacedCall("vllm", "qwen",
                        new ai.kubemoot.agent.modelserver.PlacementDecision("learned", "because", null, null)));
        when(chatService.simpleLlmCallWithTokens(any(), anyString())).thenAnswer(call -> {
            String prompt = call.getArgument(1);
            var reply = new ChatService.SimpleLlmResult(prompt.contains(DECIDE) ? decision : selection, 10, 5);
            return prompt.contains(DECIDE) ? reply.ranOn(use) : reply;
        });

        settleWithUnread();

        var calls = orchestrator.receiptFor(state()).path("calls");
        assertEquals(1, calls.size(), calls.toString());
        assertEquals("reading", calls.get(0).path("phase").asText());
        assertEquals("coordinator", calls.get(0).path("agent").asText());
    }

    @Test
    void aReaderThatFailsLeavesTheGroupNotReadAndTheThreadProceeds() throws Exception {
        settleWithUnread();

        reply(tasks().get(0), "failure");
        agreesNow(T, "the log closes the reading of a failed reader");

        assertTrue(synthesisPrompt().contains("from " + METRICS + ", tool pods_list"));
    }

    @Test
    void whatAFailedReaderReadIsNotCalledUnreadNorKnown() throws Exception {
        settleWithUnread();

        reply(tasks().get(0), "failure", PODS);
        agreesNow(T, "the log holds what the failed reader opened");
        assertEquals(Set.of(), state().readings.readKeys());
        assertEquals(Set.of(PODS), CoordinatorStateReducer.reduce(forThread(T)).readings.silentKeys());
        String prompt = synthesisPrompt();

        assertTrue(prompt.contains("Opened, nothing reported: from " + METRICS + ", tool pods_list"), prompt);
        assertFalse(prompt.contains("Not shown: from " + METRICS), prompt);
        for (var event : forThread(T)) {
            BusContractTest.assertEventConforms(event);
        }
    }

    @Test
    void whatAReaderReportedAtItsTurnLimitCountsAsRead() throws Exception {
        settleWithUnread();

        send(T, readerOf(tasks().get(0)), "failure", "turn limit; found 11 pods", "{\"reading\":\""
                + taskId(tasks().get(0)) + "\",\"closingReport\":true,\"readKeys\":[\"" + PODS + "\"]}");
        quiesce();
        agreesNow(T, "the reader said what it found");

        var rebuilt = CoordinatorStateReducer.reduce(forThread(T));
        assertEquals(Set.of(PODS), rebuilt.readings.readKeys());
        assertEquals(Set.of(), rebuilt.readings.silentKeys());
        assertEquals(state().readings.readKeys(), rebuilt.readings.readKeys());
        assertFalse(synthesisPrompt().contains("from " + METRICS + ", tool pods_list"));
        for (var event : forThread(T)) {
            BusContractTest.assertEventConforms(event);
        }
    }

    @Test
    void aReaderThatStandsAsideReportedNothingFromWhatItRead() throws Exception {
        settleWithUnread();

        reply(tasks().get(0), "stand_aside", PODS);
        agreesNow(T, "the log holds what the reader opened");
        assertEquals(Set.of(PODS), CoordinatorStateReducer.reduce(forThread(T)).readings.silentKeys());

        assertTrue(synthesisPrompt().contains("Opened, nothing reported: from " + METRICS));
    }

    @Test
    void aTaskThatMissesItsDeadlineEndsAloneAndTheOtherGoesOn() throws Exception {
        decision = readings(task(COMPUTE, PODS), task(COMPUTE, NODES));
        settleWithUnread();
        state().readings.dueBy(taskId(tasks().get(0)), 0L);

        sweepNow();

        assertEquals(2, tasks().size(), "nothing is sent again");
        assertTrue(state().failureSignals.containsKey(COMPUTE));
        // the coordinator's own failure message for the missed deadline comes back to it
        send(T, COMPUTE, "failure", "Evaluation timed out", "{\"synthesizedBy\":\"coordinator\"}");
        assertTrue(state().readings.sentTo(COMPUTE).isPresent(), "its echo does not end the second reading");
        assertTrue(state().pendingEvaluations.containsKey(COMPUTE), "which keeps a deadline");
        var rebuilt = CoordinatorStateReducer.reduce(forThread(T));
        assertTrue(rebuilt.readings.sentTo(COMPUTE).isPresent(), "replayed, the reading is open");
        assertTrue(rebuilt.pending.containsKey(COMPUTE), "and it has a deadline");
        reply(tasks().get(1), "agree", NODES);
        assertTrue(synthesisPrompt().contains("from " + METRICS + ", tool pods_list"));
    }

    @Test
    void aLateSignalOfAnEarlierTurnLeavesTheReaderAwaited() throws Exception {
        settleWithUnread();

        send(T, COMPUTE, "stand_aside", "nothing to add", null);

        assertTrue(state().readings.inProgress());
        assertTrue(state().pendingEvaluations.containsKey(COMPUTE));
    }

    @Test
    void aLateFailureOfAnEarlierTurnDoesNotEndTheReading() throws Exception {
        settleWithUnread();

        send(T, COMPUTE, "failure", "the first pass failed late", null);
        quiesce();

        assertTrue(state().readings.sentTo(COMPUTE).isPresent());
        assertTrue(state().pendingEvaluations.containsKey(COMPUTE));
        var rebuilt = CoordinatorStateReducer.reduce(forThread(T));
        assertTrue(rebuilt.readings.sentTo(COMPUTE).isPresent());
        assertTrue(rebuilt.pending.containsKey(COMPUTE));
    }

    @Test
    void aReplyOnTheClosedThreadGetsOneNewDecision() throws Exception {
        settleWithUnread();
        reply(tasks().get(0), "agree");
        synthesisPrompt();
        await(() -> state().phase == DiscussionOrchestrator.Phase.CLOSED, "not closed: " + timeline);

        send(T, "human", "reply", "And how many nodes?", null);
        decision = readings(task(COMPUTE, NODES));
        send(T, METRICS, "agree", "three", unread(PODS, "pods_list"));
        sweepNow();

        assertEquals(2, decisionPrompts.size());
        assertEquals(2, tasks().size());
        assertNotEquals(taskId(tasks().get(0)), taskId(tasks().get(1)));
        assertNotEquals(tasks().get(0).messageId(), tasks().get(1).messageId());
        var rebuilt = CoordinatorStateReducer.reduce(forThread(T));
        assertEquals(1, rebuilt.readings.question());
        assertTrue(rebuilt.readings.sentTo(COMPUTE).isPresent());
        reply(tasks().get(1), "agree");
        sweepNow();
        assertEquals(2, decisionPrompts.size(), "once within the question");
    }

    @Test
    void theHardCeilingAnswersAndSaysWhatWasNotRead() throws Exception {
        decision = readings(task(COMPUTE, PODS), task(COMPUTE, NODES));
        settleWithUnread();

        orchestrator.forceCloseIfOverCeiling(state(), Instant.now().plusSeconds(100_000));
        quiesce();

        assertEquals(DiscussionOrchestrator.Phase.CLOSED, state().phase);
        String answer = publishedOfType("synthesis").get(0).body().path("content").asText();
        assertTrue(answer.contains("Not shown: 2 stored results, 10000 bytes in all"), answer);
        String notice = answer.substring(answer.indexOf("Not shown:"));
        assertFalse(notice.contains("k8s") || notice.contains("pods_list"), "no agent or tool named: " + notice);
        assertFalse(state().readings.inProgress());
        reply(tasks().get(0), "agree", PODS);
        assertEquals(2, tasks().size(), "a late reply sends nothing");
    }

    private boolean ceilingFiresAt(long secondsFromCreation) {
        boolean fired = orchestrator.forceCloseIfOverCeiling(state(), state().threadCreated.plusSeconds(secondsFromCreation));
        return fired && state().phase == DiscussionOrchestrator.Phase.CLOSED;
    }

    @Test
    void theCeilingAllowsForAReadingRoundAndOnlyThen() throws Exception {
        start();
        long base = orchestrator.hardCeilingSeconds();
        assertTrue(ceilingFiresAt(base + 2), "with no reading round the ceiling is what it was");

        build(true);
        settleWithUnread();

        assertFalse(ceilingFiresAt(base + 2), "the readers have their time");
        assertTrue(ceilingFiresAt(base * 10));
    }

    @Test
    void theCeilingAllowsForTasksThatQueueForTheModel() throws Exception {
        decision = readings(task(COMPUTE, PODS), task(COMPUTE, NODES));
        settleWithUnread();
        long allowed = orchestrator.hardCeilingSeconds() + orchestrator.readingBudgetSeconds();

        assertFalse(ceilingFiresAt(allowed), "within the allowance");
        assertTrue(ceilingFiresAt(allowed + 1));
    }

    @Test
    void theCeilingCountsFromTheReplyThatReopenedTheThread() throws Exception {
        settleWithUnread();
        reply(tasks().get(0), "agree");
        synthesisPrompt();
        await(() -> state().phase == DiscussionOrchestrator.Phase.CLOSED, "not closed: " + timeline);
        state().threadCreated = Instant.now().minusSeconds(100_000);

        send(T, "human", "reply", "And how many nodes?", null);

        assertFalse(orchestrator.forceCloseIfOverCeiling(state(), Instant.now().plusSeconds(10)));
        var resumed = ThreadRebuilder.build(CoordinatorStateReducer.reduce(forThread(T)));
        assertFalse(orchestrator.forceCloseIfOverCeiling(resumed, Instant.now().plusSeconds(10)),
                "a resumed thread counts from its resume");
    }

    @Test
    void aCeilingHitWhileTheDraftIsRatifiedStillSaysWhatWasNotRead() throws Exception {
        settleWithUnread();
        state().phase = DiscussionOrchestrator.Phase.RATIFY;
        state().ratify.begin("Eleven pods.", java.util.Set.of(METRICS), Instant.now());

        assertTrue(ceilingFiresAt(100_000));

        String answer = publishedOfType("synthesis").get(0).body().path("content").asText();
        assertTrue(answer.startsWith("Eleven pods.") && answer.contains("Not shown: 2 stored results"), answer);
    }

    /** The answer of a thread whose two agents said {@code first} and {@code second}, with no reader in the crew. */
    private boolean unreadableStore;

    private String answerWithoutReaders(String first, String second, boolean listUnread) throws Exception {
        readersInCrew = false;
        build(true);
        if (unreadableStore) {
            var store = natsProvider.getConnection().objectStore(SCOPE.workspaceBucket());
            when(store.get(anyString(), any(OutputStream.class))).thenThrow(new java.io.IOException("unreadable"));
        }
        start();
        send(T, METRICS, "agree", first, listUnread ? unread(PODS, "pods_list") : null);
        send(T, WORKLOADS, "agree", second, listUnread ? unread(NODES, "nodes_list") : null);
        sweepNow();
        if (state().phase == DiscussionOrchestrator.Phase.REVIEW) {
            send(T, ANALYST, "agree", second, null);
            sweepNow();
        }
        await(() -> !publishedOfType("synthesis").isEmpty(), "no answer: " + timeline);
        return publishedOfType("synthesis").get(0).body().path("content").asText();
    }

    private static final String NOTICE = "Not shown: 2 stored results, 10000 bytes in all";

    @Test
    void anAnswerAfterAFailedSynthesisSaysWhatWasNotRead() throws Exception {
        synthesisText = null;

        String answer = answerWithoutReaders("eleven pods", "three nodes", true);

        assertTrue(answer.contains(NOTICE), answer);
    }

    @Test
    void anAnswerAfterAnEmptySynthesisSaysWhatWasNotRead() throws Exception {
        synthesisText = "";

        String answer = answerWithoutReaders("eleven pods", "three nodes", true);

        assertTrue(answer.contains(NOTICE), answer);
    }

    @Test
    void theNoDataAnswerSaysWhatWasNotRead() throws Exception {
        unreadableStore = true;
        String call = "[CALL key=k8s-metrics/001-pods_list tool=pods_list args={} bytes=5000]";

        String answer = answerWithoutReaders(call, call, true);

        assertTrue(synthesisPrompts.isEmpty(), "answered without the model");
        assertTrue(answer.contains(NOTICE), answer);
    }

    @Test
    void anAnswerWithNothingUnreadHasNoNotice() throws Exception {
        synthesisText = null;

        String answer = answerWithoutReaders("eleven pods", "three nodes", false);

        assertFalse(answer.contains("Not shown:"), answer);
    }

    @Test
    void aDecisionMadeForAnEarlierQuestionSendsNothing() throws Exception {
        duringDecision = () -> state().readings.newQuestion();

        settleWithUnread();

        assertTrue(tasks().isEmpty());
        assertFalse(state().readings.decided());
        assertTrue(events("reading_decided").isEmpty());
    }

    @Test
    void aRepeatedReplyAndAReplyAfterTheThreadMovedOnChangeNothing() throws Exception {
        settleWithUnread();
        var task = tasks().get(0);
        reply(task, "agree", PODS);
        reply(task, "agree", NODES);

        assertEquals(java.util.Set.of(PODS), state().readings.readKeys(), "the repeat adds no read");
        synthesisPrompt();
        reply(task, "agree", NODES);
        assertEquals(java.util.Set.of(PODS), state().readings.readKeys());
    }

    @Test
    void aThreadGetsOneReadingDecision() throws Exception {
        settleWithUnread();
        reply(tasks().get(0), "agree");

        synthesisPrompt();

        assertEquals(1, decisionPrompts.size(), "what stayed unread is not decided about again");
        assertEquals(1, events("reading_decided").size());
    }

    @Test
    void anEmptyDecisionOrOneThatCannotBeReadProceeds() throws Exception {
        decision = "no JSON here";
        settleWithUnread();

        assertTrue(tasks().isEmpty());
        assertTrue(synthesisPrompt().contains("Not shown:"));
        assertEquals(1, events("reading_decided").size());
    }

    @Test
    void aCutOffDecisionIsNeverReadAsNoTasks() throws Exception {
        decision = "Here: {\"readings\": [], \"note\": {\"a\": \"x\"}";

        settleWithUnread();

        assertEquals(0, tasks().size());
        assertTrue(synthesisPrompt().contains("Not shown: from " + METRICS));
    }

    @Test
    void aDecisionThatOpensWithProseIsStillTaken() throws Exception {
        decision = "The pods have to be read.\n" + readings(task(COMPUTE, PODS));

        settleWithUnread();

        assertEquals(1, tasks().size());
    }

    @Test
    void theDecisionCallsTokensCountAmongTheSelectionTokens() throws Exception {
        start();
        long in = state().triageInputTokens;
        long out = state().triageOutputTokens;
        send(T, METRICS, "agree", "eleven pods, I think", unread(PODS, "pods_list"));
        send(T, WORKLOADS, "agree", "three nodes", unread(NODES, "nodes_list"));
        sweepNow();

        assertEquals(in + 10, state().triageInputTokens);
        assertEquals(out + 5, state().triageOutputTokens);
    }

    @Test
    void aCrewWithNoReaderHasNoReadingRound() throws Exception {
        readersInCrew = false;
        build(true);

        settleWithUnread();

        assertTrue(decisionPrompts.isEmpty());
        assertNotEquals(DiscussionOrchestrator.Phase.EVALUATING, state().phase, "it settles as before");
        assertTrue(events("reading_decided").isEmpty());
    }

    @Test
    void withNothingUnreadThereIsNoDecision() throws Exception {
        start();
        send(T, METRICS, "agree", "eleven pods", null);
        send(T, WORKLOADS, "agree", "three nodes", null);

        sweepNow();

        assertTrue(decisionPrompts.isEmpty());
        assertNotEquals(DiscussionOrchestrator.Phase.EVALUATING, state().phase);
    }

    @Test
    void aListedKeyWithNoStoredResultNeedsNoDecisionAndTheThreadKeepsIt() throws Exception {
        start();
        send(T, METRICS, "agree", "eleven pods", unread(METRICS + "/009-gone", "pods_list"));
        send(T, WORKLOADS, "agree", "three nodes", null);

        sweepNow();
        sweepNow();

        assertTrue(decisionPrompts.isEmpty());
        assertFalse(state().readings.decided(), "the thread has not used its decision");
        assertNotEquals(DiscussionOrchestrator.Phase.EVALUATING, state().phase);
    }

    @Test
    void aStopWhileAReaderWorksClosesTheThread() throws Exception {
        settleWithUnread();

        send(T, "human", "stop_requested", "", null);

        assertEquals(DiscussionOrchestrator.Phase.CLOSED, state().phase);
        assertTrue(synthesisPrompts.isEmpty());
    }

    @Test
    void theReadingTaskIsNotPartOfTheCoordinatorsThread() throws Exception {
        settleWithUnread();
        var task = tasks().get(0).body();

        orchestrator.handleMessage(MAPPER.writeValueAsString(task));

        assertTrue(state().messages.stream().noneMatch(m -> m.messageType().equals(ReadingRound.MSG_READING_TASK)));
    }

    @Test
    void aRestartedCoordinatorSendsTheOpenTaskAgainAndFinishesTheRound() throws Exception {
        decision = readings(task(COMPUTE, PODS), task(COMPUTE, NODES));
        settleWithUnread();
        var sentBefore = tasks().get(0);
        var events = List.copyOf(eventLog.events());
        var subject = eventLog.subjects().get(0);
        var said = List.copyOf(inbound);

        published.clear();
        build(true);
        eventLog.preload(subject, events);
        startResume(said.stream().map(i -> new TimedMessage(i.position(), 0, i.subject(), i.json())).toList());

        assertEquals(2, tasks().size(), "what was sent is sent again");
        assertEquals(sentBefore.messageId(), tasks().get(0).messageId(), "with the same id, so it is dropped as a repeat");
        assertNotEquals(tasks().get(0).messageId(), tasks().get(1).messageId());
        assertTrue(state().readings.inProgress());
        assertTrue(state().pendingEvaluations.containsKey(COMPUTE));
        reply(tasks().get(0), "agree", PODS);
        reply(tasks().get(1), "agree", NODES);
        assertFalse(synthesisPrompt().contains("Not shown:"));
        assertEquals(1, decisionPrompts.size(), "the decision is not made again");
    }

    @Test
    void aRestartAfterTheReplyAppliesItAndProceeds() throws Exception {
        settleWithUnread();
        var events = List.copyOf(eventLog.events());
        var subject = eventLog.subjects().get(0);
        reply(tasks().get(0), "agree", PODS);
        var said = List.copyOf(inbound);

        published.clear();
        build(true);
        eventLog.preload(subject, events);
        startResume(said.stream().map(i -> new TimedMessage(i.position(), 0, i.subject(), i.json())).toList());

        assertFalse(state().readings.inProgress(), "the reply sent while no coordinator ran ends the reading");
        assertFalse(synthesisPrompt().contains("from " + METRICS + ", tool pods_list"));
    }

    @Test
    void aLogWithoutReadingEventsLeavesTheReadingRoundUnused() throws Exception {
        start();
        send(T, METRICS, "agree", "eleven pods", null);
        send(T, WORKLOADS, "agree", "three nodes", null);
        sweepNow();

        var rebuilt = CoordinatorStateReducer.reduce(forThread(T));

        assertFalse(rebuilt.readings.decided());
        assertFalse(rebuilt.readings.inProgress());
        assertEquals(java.util.Optional.empty(), rebuilt.readings.takeSettled("EVALUATING"));
    }

    @Test
    void theReaderListIgnoresTheCoordinatorAndAgentsWithoutTheMark() throws Exception {
        JsonNode resumes = MAPPER.readTree(resumesJson());
        assertEquals(4, resumes.size());
        settleWithUnread();
        assertFalse(decisionPrompts.get(0).contains("- coordinator"));
    }
}
