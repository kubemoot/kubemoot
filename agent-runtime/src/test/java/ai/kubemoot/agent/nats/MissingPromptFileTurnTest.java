package ai.kubemoot.agent.nats;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.ArgumentMatchers.anyString;
import static org.mockito.Mockito.atLeastOnce;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.verify;
import static org.mockito.Mockito.when;

import ai.kubemoot.agent.chat.ChatService;
import ai.kubemoot.agent.prompt.PromptFiles;
import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import io.nats.client.Connection;
import java.nio.file.Path;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;
import org.mockito.ArgumentCaptor;

/**
 * An agent whose prompt files are missing ends the turn it was woken for with a failure signal that
 * names the file. The coordinator never waits on a turn that cannot send anything.
 */
class MissingPromptFileTurnTest {

    private static final String SUBJECT = "kubemoot.discuss.ns-a.nocrew.broadcast.t1";
    private static final ObjectMapper MAPPER = new ObjectMapper();

    @TempDir
    Path empty;

    @AfterEach
    void restore() {
        PromptFiles.useDirectory(null);
    }

    private static DiscussionSubscriber subscriber(Connection conn) {
        var natsProvider = mock(NatsConnectionProvider.class);
        when(natsProvider.scope()).thenReturn(CrewScope.of("ns-a", null));
        when(natsProvider.getConnection()).thenReturn(conn);
        var metrics = new DiscussionMetrics(new io.micrometer.core.instrument.simple.SimpleMeterRegistry());
        return new DiscussionSubscriber(natsProvider, mock(ChatService.class), metrics,
                DiscussionSubscriberHelpersTest.stubProperties("k8s-nodes", "kubernetes", null, false));
    }

    private static JsonNode lastPublished(Connection conn) throws Exception {
        var payload = ArgumentCaptor.forClass(byte[].class);
        verify(conn, atLeastOnce()).publish(anyString(), payload.capture());
        return MAPPER.readTree(payload.getValue());
    }

    @Test
    void aRecheckWithoutItsFileEndsAsAFailureSignal() throws Exception {
        var conn = mock(Connection.class);
        var sub = subscriber(conn);
        var recheck = new DiscussionSubscriber.Recheck("t1/q1", "analyst", "", false);
        var evaluation = new DiscussionSubscriber.PendingEvaluation("t1", "conversation", true,
                RecheckText.MSG_QUESTION_ASKED, 0, "", recheck);
        PromptFiles.useDirectory(empty);

        sub.recheckAndRespond(SUBJECT, evaluation);

        var msg = lastPublished(conn);
        assertEquals("failure", msg.path("messageType").asText());
        assertTrue(msg.path("content").asText().contains("recheck.md"), msg.toString());
    }

    @Test
    void aRatificationWithoutItsFileEndsAsAFailureSignal() throws Exception {
        var conn = mock(Connection.class);
        var sub = subscriber(conn);
        PromptFiles.useDirectory(empty);

        sub.ratifyAndRespond(SUBJECT, "t1", "conversation", 1, "d-1");

        var msg = lastPublished(conn);
        assertEquals("failure", msg.path("messageType").asText());
        assertTrue(msg.path("content").asText().contains("ratify.md"), msg.toString());
    }

    @Test
    void aThreadThatCannotBeFormattedEndsAsAFailureSignal() throws Exception {
        var conn = mock(Connection.class);
        var sub = subscriber(conn);
        PromptFiles.useDirectory(empty);

        sub.handleMessageForTest(SUBJECT, "{\"messageType\":\"draft\",\"threadId\":\"t1\","
                + "\"agentName\":\"coordinator\",\"messageId\":\"d1\",\"content\":\"14 nodes.\","
                + "\"metadata\":{\"draftId\":\"d-7\",\"round\":1,\"innerCircle\":[\"k8s-nodes\"]}}");

        var msg = lastPublished(conn);
        assertEquals("failure", msg.path("messageType").asText());
        assertTrue(msg.path("content").asText().contains("discussion.md"), msg.toString());
    }

    @Test
    void theJetStreamPathAlsoPublishesTheFailureAndAcks() throws Exception {
        var conn = mock(Connection.class);
        var sub = subscriber(conn);
        PromptFiles.useDirectory(empty);
        var natsMsg = mock(io.nats.client.Message.class);
        when(natsMsg.getSubject()).thenReturn(SUBJECT);
        when(natsMsg.getData()).thenReturn(("{\"messageType\":\"draft\",\"threadId\":\"t1\","
                + "\"agentName\":\"coordinator\",\"messageId\":\"d1\",\"content\":\"14 nodes.\","
                + "\"metadata\":{\"draftId\":\"d-7\",\"round\":1,\"innerCircle\":[\"k8s-nodes\"]}}").getBytes());

        sub.handleJetStreamMessage(natsMsg);

        var msg = lastPublished(conn);
        assertEquals("failure", msg.path("messageType").asText());
        assertTrue(msg.path("content").asText().contains("discussion.md"), msg.toString());
        verify(natsMsg).ack();
    }
}
