package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.chat.ChatService;
import ai.kubemoot.agent.chat.TurnStoppedException;
import ai.kubemoot.agent.signal.SignalTestKinds;
import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import io.micrometer.core.instrument.simple.SimpleMeterRegistry;
import io.nats.client.Connection;
import io.nats.client.Message;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.Test;

import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.concurrent.BlockingQueue;
import java.util.concurrent.ConcurrentHashMap;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.LinkedBlockingQueue;
import java.util.concurrent.TimeUnit;
import java.util.stream.IntStream;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertNotNull;
import static org.junit.jupiter.api.Assertions.assertNull;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.ArgumentMatchers.anyBoolean;
import static org.mockito.ArgumentMatchers.anyString;
import static org.mockito.Mockito.doAnswer;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.when;

/** Several reading turns of one agent at once; every wait here is for an event, none for a length of time. */
class ReadingTurnsAtOnceTest {

    private static final ObjectMapper MAPPER = new ObjectMapper();
    private static final String SUBJECT = "kubemoot.discuss.ns-a.nocrew.broadcast.t1";
    private static final String AGENT = "compute";
    private static final long LIMIT_SECONDS = 20; // a safety net: a passing run never waits this long

    private final BlockingQueue<String> started = new LinkedBlockingQueue<>();
    private final BlockingQueue<JsonNode> published = new LinkedBlockingQueue<>();
    private final Map<String, CountDownLatch> gates = new ConcurrentHashMap<>();
    private final Map<String, RuntimeException> failures = new ConcurrentHashMap<>();
    private final Set<String> cleared = ConcurrentHashMap.newKeySet();
    private final ChatService chat = mock(ChatService.class);
    private final DiscussionSubscriber subscriber = subscriber();

    private DiscussionSubscriber subscriber() {
        var conn = mock(Connection.class);
        doAnswer(inv -> published.add(MAPPER.readTree((byte[]) inv.getArgument(1))))
                .when(conn).publish(anyString(), any(byte[].class));
        var nats = mock(NatsConnectionProvider.class);
        when(nats.scope()).thenReturn(CrewScope.of("ns-a", null));
        when(nats.getConnection()).thenReturn(conn);
        when(chat.directChat(any(), anyBoolean(), any())).thenAnswer(inv -> {
            ChatService.ChatRequest request = inv.getArgument(0);
            String conversation = request.conversationId();
            started.add(conversation);
            assertTrue(gate(conversation).await(LIMIT_SECONDS, TimeUnit.SECONDS), conversation + " never released");
            var failure = failures.get(conversation);
            if (failure != null) {
                throw failure;
            }
            return new ChatService.ChatResult("c", "Read " + conversation, "m", "t1", 10, 5, "s", "");
        });
        doAnswer(inv -> cleared.add(inv.getArgument(0))).when(chat).clearConversation(anyString());
        return new DiscussionSubscriber(nats, chat, new DiscussionMetrics(new SimpleMeterRegistry()),
                DiscussionSubscriberHelpersTest.stubProperties(AGENT, "kubernetes", null, false, SignalTestKinds.PANEL));
    }

    @AfterEach
    void releaseAll() {
        IntStream.range(1, 10).forEach(n -> gate(conversation(n)).countDown());
        subscriber.stopRetrying();
    }

    private CountDownLatch gate(String conversation) {
        return gates.computeIfAbsent(conversation, k -> new CountDownLatch(1));
    }

    private static String conversation(int n) {
        return "t1#reading-" + n;
    }

    private static Message message(String body) {
        var message = mock(Message.class);
        when(message.getSubject()).thenReturn(SUBJECT);
        when(message.getData()).thenReturn(body.getBytes(StandardCharsets.UTF_8));
        return message;
    }

    private Message deliver(int n) {
        var message = message("{\"messageType\":\"reading_task\",\"threadId\":\"t1\",\"agentName\":\"coordinator\","
                + "\"messageId\":\"m" + n + "\",\"content\":\"[READING] read k8s/00" + n + "\",\"metadata\":"
                + "{\"reading\":\"reading-" + n + "\",\"innerCircle\":[\"" + AGENT + "\"]}}");
        subscriber.handleJetStreamMessage(message);
        return message;
    }

    private Set<String> startedTurns(int count) throws InterruptedException {
        List<String> names = new ArrayList<>();
        for (int i = 0; i < count; i++) {
            String name = started.poll(LIMIT_SECONDS, TimeUnit.SECONDS);
            assertNotNull(name, "only " + names + " started");
            names.add(name);
        }
        return Set.copyOf(names);
    }

    /** The next published signal of {@code type}, past the others. */
    private JsonNode next(String type) throws InterruptedException {
        for (;;) {
            var signal = published.poll(LIMIT_SECONDS, TimeUnit.SECONDS);
            assertNotNull(signal, "no " + type + " was published");
            if (type.equals(signal.path("messageType").asText())) {
                return signal;
            }
        }
    }

    private static String task(JsonNode signal) {
        return signal.path("metadata").path("reading").asText();
    }

    @Test
    void threeTasksRunAtOnceAndTheFourthStartsWhenOneEnds() throws InterruptedException {
        IntStream.rangeClosed(1, 4).forEach(this::deliver);

        assertEquals(Set.of(conversation(1), conversation(2), conversation(3)), startedTurns(ReadingOrder.AT_ONCE));
        assertNull(started.peek(), "the fourth waits for a thread");

        gate(conversation(2)).countDown();

        assertEquals(Set.of(conversation(4)), startedTurns(1));
        var answer = next("agree");
        assertEquals("reading-2", task(answer));
        assertTrue(answer.path("content").asText().contains(conversation(2)), answer.toString());
    }

    @Test
    void eachTurnClearsItsOwnConversationAndNoneUsesTheThreads() throws InterruptedException {
        deliver(1);
        deliver(2);
        startedTurns(2);

        gate(conversation(1)).countDown();
        gate(conversation(2)).countDown();
        next("agree");
        next("agree");
        subscriber.stopRetrying();

        assertTrue(subscriber.awaitReadingTurns(LIMIT_SECONDS));
        assertEquals(Set.of(conversation(1), conversation(2)), cleared);
    }

    @Test
    void oneTaskFailingLeavesTheOthersToFinish() throws IOException, InterruptedException {
        failures.put(conversation(2), new IllegalStateException("model gone"));
        IntStream.rangeClosed(1, 3).forEach(this::deliver);
        startedTurns(3);

        gate(conversation(2)).countDown();
        var failure = next("failure");
        gate(conversation(1)).countDown();
        var first = next("agree");
        gate(conversation(3)).countDown();
        var third = next("agree");

        assertEquals("reading-2", task(failure));
        assertEquals("reading-1", task(first));
        assertEquals("reading-3", task(third));
        BusContractTest.assertMessageConforms(failure);
    }

    @Test
    void aFailureAfterAnotherTaskAnsweredIsStillPublished() throws InterruptedException {
        failures.put(conversation(2), new IllegalStateException("model gone"));
        deliver(1);
        deliver(2);
        startedTurns(2);

        gate(conversation(1)).countDown();
        next("agree");
        gate(conversation(2)).countDown();

        assertEquals("reading-2", task(next("failure")), "the other task's answer is not this one's");
    }

    @Test
    void aTaskWithNoRoomIsAnsweredAsFailedAndAcknowledged() throws IOException, InterruptedException {
        IntStream.rangeClosed(1, 2 * ReadingOrder.AT_ONCE).forEach(this::deliver);
        var refused = deliver(7);

        var failure = next("failure");

        assertEquals("reading-7", task(failure));
        assertEquals("no_turn_free", failure.path("metadata").path("failureType").asText());
        org.mockito.Mockito.verify(refused).ack();
        BusContractTest.assertMessageConforms(failure);
    }

    @Test
    void readingsDoNotHoldUpAnyOtherTurn() throws InterruptedException {
        IntStream.rangeClosed(1, 3).forEach(this::deliver);
        startedTurns(3);
        gate("t2").countDown();

        subscriber.handleJetStreamMessage(message("{\"messageType\":\"advisory_ready\",\"threadId\":\"t2\","
                + "\"agentName\":\"coordinator\",\"messageId\":\"s1\",\"content\":\"How many pods?\","
                + "\"metadata\":{\"innerCircle\":[\"" + AGENT + "\"]}}"));

        assertEquals(Set.of("t2"), startedTurns(1), "a first pass runs while every reading turn is busy");
    }

    @Test
    void aStoppedThreadStartsNoWaitingTaskAndItsRunningOnesPublishNothingMore()
            throws IOException, InterruptedException {
        IntStream.rangeClosed(1, 4).forEach(n -> failures.put(conversation(n), new TurnStoppedException()));
        IntStream.rangeClosed(1, 4).forEach(this::deliver);
        startedTurns(3);
        subscriber.admitForEvaluation("{\"messageType\":\"thread_close\",\"threadId\":\"t1\","
                + "\"agentName\":\"coordinator\",\"messageId\":\"c1\",\"content\":\"\"}");

        IntStream.rangeClosed(1, 3).forEach(n -> gate(conversation(n)).countDown());
        subscriber.stopRetrying();
        assertTrue(subscriber.awaitReadingTurns(LIMIT_SECONDS), "every turn ended");

        assertNull(started.peek(), "the waiting task never started");
        assertTrue(published.stream().noneMatch(s -> "failure".equals(s.path("messageType").asText())
                || "agree".equals(s.path("messageType").asText())), published.toString());
    }

    private static String running(JsonNode signal) {
        return signal.path("metadata").path("readingRunning").asText();
    }

    @Test
    void anAcceptedTaskSaysSoAtOnceEvenWhileItWaitsForAThread() throws IOException, InterruptedException {
        IntStream.rangeClosed(1, 4).forEach(this::deliver);
        startedTurns(3);

        var beats = new java.util.HashSet<String>();
        JsonNode last = null;
        while (beats.size() < 4) {
            last = next("heartbeat");
            beats.add(running(last));
        }

        assertEquals(Set.of("reading-1", "reading-2", "reading-3", "reading-4"), beats);
        assertNull(started.peek(), "the fourth has not started");
        BusContractTest.assertMessageConforms(last);
    }

    @Test
    void aWaitingTaskOfAThreadThatEndedIsSkippedAndAcknowledged() throws IOException, InterruptedException {
        IntStream.rangeClosed(1, 3).forEach(this::deliver);
        var waiting = deliver(4);
        startedTurns(3);
        subscriber.admitForEvaluation("{\"messageType\":\"stop_requested\",\"threadId\":\"t1\","
                + "\"agentName\":\"human\",\"messageId\":\"st\",\"content\":\"\"}");

        IntStream.rangeClosed(1, 3).forEach(n -> gate(conversation(n)).countDown());

        org.mockito.Mockito.verify(waiting, org.mockito.Mockito.timeout(LIMIT_SECONDS * 1000)).ack();
        assertNull(started.peek(), "it never started");
    }

    @Test
    void aStoppingPodStartsNoWaitingTaskAndLeavesItToBeDeliveredAgain() throws InterruptedException {
        IntStream.rangeClosed(1, 3).forEach(this::deliver);
        var waiting = deliver(4);
        startedTurns(3);

        subscriber.stopRetrying();
        var late = deliver(5);
        IntStream.rangeClosed(1, 3).forEach(n -> gate(conversation(n)).countDown());

        assertTrue(subscriber.awaitReadingTurns(LIMIT_SECONDS), "the running turns ended");
        assertNull(started.peek(), "neither the waiting nor the late task started");
        org.mockito.Mockito.verify(waiting, org.mockito.Mockito.never()).ack();
        org.mockito.Mockito.verify(late).ack();
    }

    @Test
    void eachTurnsHeartbeatNamesItsOwnTask() throws InterruptedException {
        subscriber.heartbeatInitialDelaySeconds = 0;
        deliver(1);
        deliver(2);
        startedTurns(2);

        // Each was already heard once on admission; with no initial delay the turn's own heartbeat follows.
        var named = new java.util.HashSet<String>();
        while (named.size() < 2) {
            named.add(running(next("heartbeat")));
        }

        assertEquals(Set.of("reading-1", "reading-2"), named);
    }
}
