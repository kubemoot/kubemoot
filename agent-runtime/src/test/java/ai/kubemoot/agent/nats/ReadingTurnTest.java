package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.chat.ChatService;
import ai.kubemoot.agent.chat.ReadingScope;
import ai.kubemoot.agent.signal.SignalScope;
import ai.kubemoot.agent.signal.SignalTestKinds;
import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import io.micrometer.core.instrument.simple.SimpleMeterRegistry;
import io.nats.client.Connection;
import org.junit.jupiter.api.Test;
import org.mockito.ArgumentCaptor;

import java.util.ArrayList;
import java.util.List;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertNotNull;
import static org.junit.jupiter.api.Assertions.assertNull;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.ArgumentMatchers.anyBoolean;
import static org.mockito.ArgumentMatchers.anyString;
import static org.mockito.Mockito.atLeastOnce;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.verify;
import static org.mockito.Mockito.when;

/** An agent's side of a reading task: who wakes, what the turn is given and what its signal says. */
class ReadingTurnTest {

    private static final ObjectMapper MAPPER = new ObjectMapper();
    private static final String SUBJECT = "kubemoot.discuss.ns-a.nocrew.broadcast.t1";
    private static final String AGENT = "compute";
    private static final String TEXT = "[READING] Stored results to read: k8s/001-pods_list";

    private static DiscussionSubscriber subscriber(Connection conn, ChatService chat) {
        var natsProvider = mock(NatsConnectionProvider.class);
        when(natsProvider.scope()).thenReturn(CrewScope.of("ns-a", null));
        when(natsProvider.getConnection()).thenReturn(conn);
        return new DiscussionSubscriber(natsProvider, chat, new DiscussionMetrics(new SimpleMeterRegistry()),
                DiscussionSubscriberHelpersTest.stubProperties(AGENT, "kubernetes", null, false, SignalTestKinds.PANEL));
    }

    private static String task(String id, String messageId, String reader) {
        return "{\"messageType\":\"reading_task\",\"threadId\":\"t1\",\"agentName\":\"coordinator\","
                + "\"messageId\":\"" + messageId + "\",\"content\":\"" + TEXT + "\",\"metadata\":{\"reading\":\"" + id
                + "\",\"innerCircle\":[\"" + reader + "\"]}}";
    }

    private static JsonNode lastPublished(Connection conn) throws Exception {
        var payload = ArgumentCaptor.forClass(byte[].class);
        verify(conn, atLeastOnce()).publish(anyString(), payload.capture());
        var all = payload.getAllValues();
        return MAPPER.readTree(all.get(all.size() - 1));
    }

    @Test
    void onlyTheNamedReaderWakesAndItIsGivenTheTaskAlone() throws Exception {
        var sub = subscriber(mock(Connection.class), mock(ChatService.class));
        sub.admitForEvaluation("{\"messageType\":\"agree\",\"threadId\":\"t1\",\"agentName\":\"k8s\","
                + "\"messageId\":\"a1\",\"content\":\"earlier chatter\"}");

        var mine = sub.admitForEvaluation(task("reading-1", "m1", AGENT));

        assertEquals(TEXT, mine.conversation(), "nothing of the thread's history");
        assertEquals("reading-1", mine.readingTask());
        assertNull(sub.admitForEvaluation(task("reading-2", "m2", "k8s-storage")), "another agent is not woken");
        assertNull(sub.admitForEvaluation(task("reading-1", "m1", AGENT)), "a repeated message is dropped");
        for (int i = 0; i < 20; i++) {
            assertNotNull(sub.admitForEvaluation(task("reading-" + i, "r" + i, AGENT)),
                    "the rate limit never refuses a reading");
        }
    }

    @Test
    void theTurnIsItsOwnConversationWithoutASignalToolAndItsSignalNamesTheTask() throws Exception {
        var conn = mock(Connection.class);
        var chat = mock(ChatService.class);
        var conversations = new ArrayList<String>();
        when(chat.directChat(any(), anyBoolean(), any())).thenAnswer(inv -> {
            ChatService.ChatRequest request = inv.getArgument(0);
            conversations.add(request.conversationId());
            assertTrue(ReadingScope.active(), "the turn's reads are noted");
            assertNull(SignalScope.current(), "a reader cannot leave its task waiting on a question");
            assertTrue(request.message().endsWith(TEXT), request.message());
            assertEquals("t1", request.discussionThreadId());
            return new ChatService.ChatResult("c", "There are 11 pods.", "m", "t1", 10, 5, "s", "");
        });
        var sub = subscriber(conn, chat);

        sub.readAndRespond(SUBJECT, sub.admitForEvaluation(task("reading-1", "m1", AGENT)));

        JsonNode signal = lastPublished(conn);
        assertEquals("agree", signal.path("messageType").asText());
        assertEquals("reading-1", signal.path("metadata").path("reading").asText());
        assertTrue(signal.path("metadata").path("readKeys").isArray(), signal.toString());
        assertEquals(List.of("t1#reading-1"), conversations);
        verify(chat).clearConversation("t1#reading-1");
        assertFalse(ReadingScope.active());
        BusContractTest.assertMessageConforms(signal);
    }

    @Test
    void aReadingTurnThatFailsSaysWhichTaskItFailed() throws Exception {
        var conn = mock(Connection.class);
        var chat = mock(ChatService.class);
        when(chat.directChat(any(), anyBoolean(), any())).thenThrow(new IllegalStateException("model gone"));
        var sub = subscriber(conn, chat);

        sub.readAndRespond(SUBJECT, sub.admitForEvaluation(task("reading-1", "m1", AGENT)));

        JsonNode signal = lastPublished(conn);
        assertEquals("failure", signal.path("messageType").asText());
        assertEquals("reading-1", signal.path("metadata").path("reading").asText());
    }

    @Test
    void aTurnWhoseThreadWasStoppedPublishesNoSignal() throws Exception {
        var conn = mock(Connection.class);
        var chat = mock(ChatService.class);
        when(chat.directChat(any(), anyBoolean(), any()))
                .thenThrow(new ai.kubemoot.agent.chat.TurnStoppedException());
        var sub = subscriber(conn, chat);

        sub.readAndRespond(SUBJECT, sub.admitForEvaluation(task("reading-1", "m1", AGENT)));

        verify(conn, org.mockito.Mockito.never()).publish(anyString(), org.mockito.ArgumentMatchers.argThat(
                (byte[] bytes) -> new String(bytes, java.nio.charset.StandardCharsets.UTF_8).contains("failure")));
    }

    @Test
    void aSignalOfAnotherTurnNamesNoTask() throws Exception {
        var conn = mock(Connection.class);
        var sub = subscriber(conn, mock(ChatService.class));

        sub.classifyAndPublishResult(SUBJECT, "t1", new ChatService.ChatResult("c", "3 pods.", "m", "t1", 1, 1, "s", ""),
                DiscussionSubscriber.SignalTiming.NONE, "static", null);

        assertTrue(lastPublished(conn).path("metadata").path("reading").isMissingNode());
    }

    @Test
    void aReadingTurnLeavesTheTriageOfAFirstPassStillRunningOnItsThread() throws Exception {
        var conn = mock(Connection.class);
        var chat = mock(ChatService.class);
        var sub = subscriber(conn, chat);
        var triageCall = new ai.kubemoot.agent.modelserver.PlacedCall("server-c", "triage-model:4b",
                new ai.kubemoot.agent.modelserver.PlacementDecision("learned", "because", null, null));
        when(chat.getToolNames()).thenReturn(List.of());
        when(chat.getTriageModelId()).thenReturn("");
        when(chat.triageChatWithTokens(anyString(), anyString())).thenReturn(new ChatService.SimpleLlmResult(
                "CONTRIBUTE", 5, 1, new ai.kubemoot.agent.chat.ModelUse("triage-model:4b", "server-c", triageCall)));
        var reading = sub.admitForEvaluation(task("reading-1", "m1", AGENT));
        var finding = new ChatService.ChatResult("c", "3 pods.", "m", "t1", 1, 1, "s", "");
        when(chat.directChat(any(), anyBoolean(), any())).thenAnswer(inv -> {
            ChatService.ChatRequest request = inv.getArgument(0);
            if ("t1".equals(request.conversationId())) { // the first pass: a reading runs while it does
                var other = new Thread(() -> sub.readAndRespond(SUBJECT, reading));
                other.start();
                other.join();
            }
            return finding;
        });

        sub.evaluateSelected(SUBJECT, "t1", "How many pods?", false);

        JsonNode firstPass = lastPublished(conn);
        assertTrue(firstPass.path("metadata").path("placementCalls").toString().contains("triage-model:4b"),
                firstPass.toString());
    }

    @Test
    void aReadingTaskForAClosedThreadDoesNothing() throws Exception {
        var chat = mock(ChatService.class);
        var sub = subscriber(mock(Connection.class), chat);
        var evaluation = sub.admitForEvaluation(task("reading-1", "m1", AGENT));
        sub.admitForEvaluation("{\"messageType\":\"thread_close\",\"threadId\":\"t1\",\"agentName\":\"coordinator\","
                + "\"messageId\":\"c1\",\"content\":\"\"}");

        sub.readAndRespond(SUBJECT, evaluation);

        verify(chat, org.mockito.Mockito.never()).directChat(any(), anyBoolean(), any());
    }
}
