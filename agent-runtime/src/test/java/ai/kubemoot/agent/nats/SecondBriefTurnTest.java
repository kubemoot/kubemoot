package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.chat.ChatService;
import ai.kubemoot.agent.signal.SignalTestKinds;
import com.fasterxml.jackson.databind.ObjectMapper;
import io.micrometer.core.instrument.simple.SimpleMeterRegistry;
import io.nats.client.Connection;
import org.junit.jupiter.api.Test;
import org.mockito.ArgumentCaptor;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertNotNull;
import static org.junit.jupiter.api.Assertions.assertNull;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.ArgumentMatchers.anyBoolean;
import static org.mockito.ArgumentMatchers.anyString;
import static org.mockito.Mockito.atLeastOnce;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.never;
import static org.mockito.Mockito.verify;
import static org.mockito.Mockito.when;

/** An agent's side of a second brief: who wakes, and what the turn is given. */
class SecondBriefTurnTest {

    private static final ObjectMapper MAPPER = new ObjectMapper();
    private static final String SUBJECT = "kubemoot.discuss.ns-a.nocrew.broadcast.t1";
    private static final String AGENT = "compute";
    private static final String BRIEF = "[SECOND BRIEF] read the field again";

    private final ChatService chat = mock(ChatService.class);
    private final Connection conn = mock(Connection.class);

    private DiscussionSubscriber subscriber() {
        var natsProvider = mock(NatsConnectionProvider.class);
        when(natsProvider.scope()).thenReturn(CrewScope.of("ns-a", null));
        when(natsProvider.getConnection()).thenReturn(conn);
        return new DiscussionSubscriber(natsProvider, chat, new DiscussionMetrics(new SimpleMeterRegistry()),
                DiscussionSubscriberHelpersTest.stubProperties(AGENT, "kubernetes", null, false, SignalTestKinds.PANEL));
    }

    private static String brief(String messageId, String reader) {
        return "{\"messageType\":\"second_brief\",\"threadId\":\"t1\",\"agentName\":\"coordinator\","
                + "\"messageId\":\"" + messageId + "\",\"content\":\"" + BRIEF + "\",\"metadata\":{"
                + "\"userQuery\":\"How many pods?\",\"innerCircle\":[\"" + reader + "\"]}}";
    }

    @Test
    void onlyTheNamedAgentWakesAndItSeesTheThreadWithTheBrief() throws Exception {
        var sub = subscriber();
        sub.admitForEvaluation("{\"messageType\":\"agree\",\"threadId\":\"t1\",\"agentName\":\"k8s\","
                + "\"messageId\":\"a1\",\"content\":\"zero pods\"}");

        var mine = sub.admitForEvaluation(brief("m1", AGENT));

        assertTrue(mine.conversation().contains("zero pods") && mine.conversation().endsWith(BRIEF),
                mine.conversation());
        assertNull(sub.admitForEvaluation(brief("m2", "k8s-storage")), "another agent is not woken");
        assertNull(sub.admitForEvaluation(brief("m1", AGENT)), "a repeated message is dropped");
        for (int i = 0; i < 20; i++) {
            assertNotNull(sub.admitForEvaluation(brief("r" + i, AGENT)), "a second brief is an owed turn");
        }
    }

    @Test
    void theTurnRunsWithoutTriageAndItsSignalAnswersTheBrief() throws Exception {
        when(chat.directChat(any(), anyBoolean(), any())).thenAnswer(inv -> {
            ChatService.ChatRequest request = inv.getArgument(0);
            assertTrue(request.message().contains(BRIEF), request.message());
            return new ChatService.ChatResult("c", "There are 11 pods.", "m", "t1", 10, 5, "s", "");
        });
        var sub = subscriber();

        sub.readAndRespond(SUBJECT, sub.admitForEvaluation(brief("m1", AGENT)));

        verify(chat, never()).triageChatWithTokens(anyString(), anyString());
        var payload = ArgumentCaptor.forClass(byte[].class);
        verify(conn, atLeastOnce()).publish(anyString(), payload.capture());
        var signal = MAPPER.readTree(payload.getValue());
        assertEquals("agree", signal.path("messageType").asText());
        BusContractTest.assertMessageConforms(signal);
    }
}
