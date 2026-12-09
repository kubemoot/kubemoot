package ai.kubemoot.agent.nats;

import io.nats.client.Message;
import org.junit.jupiter.api.Test;

import java.time.Duration;

import static org.junit.jupiter.api.Assertions.assertDoesNotThrow;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.Mockito.atLeast;
import static org.mockito.Mockito.doThrow;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.verify;

/** A request being worked on is acknowledged as in progress, several times per AckWait, until it is closed. */
class AckKeeperTest {

    private static final Duration ACK_WAIT = Duration.ofMillis(90);

    @Test
    void sendsInProgressSeveralTimesPerAckWaitWhileOpen() throws Exception {
        Message msg = mock(Message.class);
        try (var keeper = AckKeeper.start(msg, ACK_WAIT)) {
            // Four ack waits pass: at least the three per wait of the first, and in practice twelve.
            Thread.sleep(ACK_WAIT.toMillis() * 4);
            verify(msg, atLeast(AckKeeper.PER_ACK_WAIT)).inProgress();
        }
    }

    @Test
    void stopsWhenClosed() throws Exception {
        Message msg = mock(Message.class);
        var keeper = AckKeeper.start(msg, ACK_WAIT);
        Thread.sleep(ACK_WAIT.toMillis() * 2);
        keeper.close();
        Thread.sleep(ACK_WAIT.toMillis());
        int sent = org.mockito.Mockito.mockingDetails(msg).getInvocations().size();
        Thread.sleep(ACK_WAIT.toMillis() * 2);
        assertTrue(sent > 0, "it acknowledged while open");
        org.junit.jupiter.api.Assertions.assertEquals(sent, org.mockito.Mockito.mockingDetails(msg).getInvocations().size(),
                "nothing more is sent after close");
    }

    @Test
    void aFailedAcknowledgementDoesNotStopTheNextOne() throws Exception {
        Message msg = mock(Message.class);
        doThrow(new IllegalStateException("connection closed")).when(msg).inProgress();
        try (var keeper = AckKeeper.start(msg, ACK_WAIT)) {
            assertDoesNotThrow(() -> Thread.sleep(ACK_WAIT.toMillis() * 3));
            verify(msg, atLeast(2)).inProgress();
        }
    }
}
