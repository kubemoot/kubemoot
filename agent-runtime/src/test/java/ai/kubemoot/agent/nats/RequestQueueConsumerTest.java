package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.config.AgentProperties;
import io.nats.client.JetStreamApiException;
import io.nats.client.JetStreamManagement;
import io.nats.client.Message;
import org.junit.jupiter.api.Test;

import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.time.Duration;
import java.util.Optional;

import static org.junit.jupiter.api.Assertions.*;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.ArgumentMatchers.anyLong;
import static org.mockito.ArgumentMatchers.anyString;
import static org.mockito.ArgumentMatchers.isNull;
import static org.mockito.Mockito.*;

class RequestQueueConsumerTest {

    @Test
    void parseRequestExtractsAllFields() throws IOException {
        String json = """
                {
                    "message": "How many nodes are in the cluster?",
                    "conversationId": "abc-123",
                    "crew": "homelab-pilot",
                    "timestamp": "2026-03-19T10:00:00Z",
                    "use_rag": true,
                    "use_tools": false
                }
                """;

        var request = RequestQueueConsumer.parseRequest(json.getBytes(StandardCharsets.UTF_8));

        assertEquals("How many nodes are in the cluster?", request.message());
        assertEquals("abc-123", request.conversationId());
        assertEquals("homelab-pilot", request.crew());
        assertEquals("2026-03-19T10:00:00Z", request.timestamp());
        assertTrue(request.useRag());
        assertFalse(request.useTools());
    }

    @Test
    void parseRequestDefaultsRagAndToolsToTrue() throws IOException {
        String json = """
                {
                    "message": "test",
                    "conversationId": "xyz-789",
                    "crew": "hello"
                }
                """;

        var request = RequestQueueConsumer.parseRequest(json.getBytes(StandardCharsets.UTF_8));

        assertTrue(request.useRag());
        assertTrue(request.useTools());
    }

    @Test
    void consumerNameIncludesNamespaceAndCrew() {
        assertEquals("request-ns-a-homelab-pilot", CrewScope.of("ns-a", "homelab-pilot").requestConsumer());
        assertEquals("request-ns-b-hello", CrewScope.of("ns-b", "hello").requestConsumer());
    }

    @Test
    void filterSubjectIncludesNamespaceAndCrew() {
        assertEquals("kubemoot.request.ns-a.homelab-pilot.q", CrewScope.of("ns-a", "homelab-pilot").requestSubject());
        assertEquals("kubemoot.request.ns-b.hello.q", CrewScope.of("ns-b", "hello").requestSubject());
    }

    @Test
    void parseRequestHandlesMissingOptionalFields() throws IOException {
        String json = """
                {
                    "message": "minimal request"
                }
                """;

        var request = RequestQueueConsumer.parseRequest(json.getBytes(StandardCharsets.UTF_8));

        assertEquals("minimal request", request.message());
        assertEquals("", request.conversationId());
        assertEquals("", request.crew());
        assertEquals("", request.timestamp());
        assertTrue(request.useRag());
        assertTrue(request.useTools());
    }

    // The coordinator binds the durable pull consumer the operator made; it creates and deletes nothing.

    @Test
    void theRequestConsumerIsBoundByStreamAndNameNeverCreated() throws Exception {
        var provider = mock(NatsConnectionProvider.class);
        var conn = mock(io.nats.client.Connection.class);
        var js = mock(io.nats.client.JetStream.class);
        var sub = mock(io.nats.client.JetStreamSubscription.class);
        when(provider.getConnection()).thenReturn(conn);
        when(provider.scope()).thenReturn(CrewScope.of("ns-a", "crew-x"));
        when(conn.jetStream()).thenReturn(js);
        var opts = org.mockito.ArgumentCaptor.forClass(io.nats.client.PullSubscribeOptions.class);
        when(js.subscribe(org.mockito.ArgumentMatchers.isNull(), opts.capture())).thenReturn(sub);

        var consumer = new RequestQueueConsumer(provider, mock(DiscussionOrchestrator.class), props());

        assertEquals(sub, consumer.createSubscription());
        assertEquals("KUBEMOOT_REQUEST_crew-x", opts.getValue().getStream());
        assertEquals("request-ns-a-crew-x", opts.getValue().getName());
        assertTrue(opts.getValue().isBind());
        org.mockito.Mockito.verify(conn, org.mockito.Mockito.never()).jetStreamManagement();
    }

    @Test
    void aConsumerThatIsNotThereYetMeansNoSubscriptionSoTheLoopWaitsAndAsksAgain() throws Exception {
        var provider = mock(NatsConnectionProvider.class);
        var conn = mock(io.nats.client.Connection.class);
        var js = mock(io.nats.client.JetStream.class);
        when(provider.getConnection()).thenReturn(conn);
        when(provider.scope()).thenReturn(CrewScope.of("ns-a", "crew-x"));
        when(conn.jetStream()).thenReturn(js);
        when(js.subscribe(org.mockito.ArgumentMatchers.isNull(), org.mockito.ArgumentMatchers.any(
                io.nats.client.PullSubscribeOptions.class))).thenThrow(new IOException("consumer not found"));

        var consumer = new RequestQueueConsumer(provider, mock(DiscussionOrchestrator.class), props());

        org.junit.jupiter.api.Assertions.assertNull(consumer.createSubscription());
        org.mockito.Mockito.verify(conn, org.mockito.Mockito.never()).jetStreamManagement();
    }

    @Test
    void noConnectionMeansNoSubscription() {
        var provider = mock(NatsConnectionProvider.class);
        var consumer = new RequestQueueConsumer(provider, mock(DiscussionOrchestrator.class), props());
        org.junit.jupiter.api.Assertions.assertNull(consumer.createSubscription());
    }

    private static ai.kubemoot.agent.config.AgentProperties props() {
        var props = mock(ai.kubemoot.agent.config.AgentProperties.class);
        var discuss = mock(ai.kubemoot.agent.config.AgentProperties.Discuss.class);
        when(discuss.coordinator()).thenReturn(true);
        when(props.discuss()).thenReturn(discuss);
        when(props.crew()).thenReturn(java.util.Optional.of("crew-x"));
        when(props.defaultTimeZone()).thenReturn(java.util.Optional.empty());
        return props;
    }

    // --- Ack reliability + poison handling (Discussion Request Pump Can Wedge a Crew) ---

    @Test
    void ackConfirmedUsesSyncAck() throws Exception {
        Message msg = mock(Message.class);
        RequestQueueConsumer.ackConfirmed(msg);
        // Confirmed ack so a dropped ack can't leave the maxAckPending=1 slot occupied.
        verify(msg, times(1)).ackSync(any(Duration.class));
        verify(msg, never()).ack();
    }

    @Test
    void ackConfirmedFallsBackToAsyncAckWhenSyncFails() throws Exception {
        Message msg = mock(Message.class);
        doThrow(new RuntimeException("ack confirm timed out")).when(msg).ackSync(any(Duration.class));

        RequestQueueConsumer.ackConfirmed(msg); // must not propagate
        verify(msg, times(1)).ack();
    }

    @Test
    void deliveredCountReturnsZeroWhenMetadataUnavailable() {
        Message msg = mock(Message.class);
        when(msg.metaData()).thenThrow(new IllegalStateException("not a JetStream message"));
        // Robust default: never throw out of the failure path that decides dead-lettering.
        assertEquals(0L, RequestQueueConsumer.deliveredCount(msg));
    }

    // The core guarantee: a request whose orchestrate() throws must NOT propagate out
    // of processMessage (the consumer loop keeps pulling), and a poison request must be
    // dead-lettered instead of wedging the FIFO queue. This is the exact live-wedge
    // scenario the fix targets. See [[Discussion Request Pump Can Wedge a Crew]].
    @Test
    void processMessageDoesNotPropagateAndDeadLettersWhenOrchestrateThrows() throws Exception {
        var consumer = coordinatorConsumer(orchestratorThatThrows());
        Message msg = validRequestMessage();
        // metadata unavailable -> deliveredCount 0 -> dead-letter (cannot count retries)
        when(msg.metaData()).thenThrow(new IllegalStateException("no meta"));

        assertDoesNotThrow(() -> consumer.processMessage(msg));
        verify(msg, never()).ack();
        verify(msg, never()).ackSync(any(Duration.class));
        verify(msg, times(1)).term();
    }

    @Test
    void processMessageAcksOnSuccess() throws Exception {
        var orch = mock(DiscussionOrchestrator.class);
        var consumer = coordinatorConsumer(orch);
        Message msg = validRequestMessage();

        consumer.processMessage(msg);

        // the asker is always stated: no zone from the client and none from the crew means UTC
        var arrived = org.mockito.ArgumentCaptor.forClass(ai.kubemoot.agent.requester.Requester.class);
        verify(orch, times(1)).orchestrate(eq("hi"), eq("c1"), eq("demo"), arrived.capture(), isNull(), eq(0L));
        assertEquals("UTC", arrived.getValue().timeZone());
        verify(msg, times(1)).ackSync(any(Duration.class));
        verify(msg, never()).term();
    }

    // A pod shutdown interrupts orchestrate(), which returns without an answer. The
    // request goes back to the queue for the replacement coordinator instead of being
    // acked, which dropped the question and left its thread open forever.
    @Test
    void processMessageReturnsTheRequestWhenShutdownInterruptsIt() throws Exception {
        var orch = mock(DiscussionOrchestrator.class);
        when(orch.orchestrate(anyString(), anyString(), anyString(), any(), any(), anyLong())).thenAnswer(inv -> {
            Thread.currentThread().interrupt();
            return null;
        });
        var consumer = coordinatorConsumer(orch);
        Message msg = validRequestMessage();

        try {
            consumer.processMessage(msg);
        } finally {
            Thread.interrupted();
        }

        verify(msg, times(1)).nak();
        verify(msg, never()).ackSync(any(Duration.class));
        verify(msg, never()).ack();
        verify(msg, never()).term();
    }

    @Test
    void processMessageReturnsTheRequestAfterShutdownStarted() throws Exception {
        var orch = mock(DiscussionOrchestrator.class);
        var consumer = coordinatorConsumer(orch);
        consumer.onShutdown(null);
        Message msg = validRequestMessage();
        doThrow(new IllegalStateException("connection closed")).when(msg).nak();

        assertDoesNotThrow(() -> consumer.processMessage(msg));

        verify(msg, times(1)).nak();
        verify(msg, never()).ackSync(any(Duration.class));
    }

    @Test
    void processMessageAcksADiscussionThatFinishedAsShutdownBegan() throws Exception {
        var orch = mock(DiscussionOrchestrator.class);
        when(orch.orchestrate(anyString(), anyString(), anyString(), any(), any(), anyLong()))
                .thenReturn(new DiscussionOrchestrator.OrchestrateResult("t1", "answer"));
        var consumer = coordinatorConsumer(orch);
        consumer.onShutdown(null);
        Message msg = validRequestMessage();

        consumer.processMessage(msg);

        verify(msg, times(1)).ackSync(any(Duration.class));
        verify(msg, never()).nak();
    }

    // A discussion that runs for many ack waits and keeps moving is acknowledged as in progress
    // throughout, so the queue never offers it again while its coordinator lives; the request is
    // acked once, at the end. The discussion ends when the test has seen enough acknowledgements.
    @Test
    void processMessageKeepsALongDiscussionInProgressUntilItFinishes() throws Exception {
        var seen = new java.util.concurrent.CountDownLatch(AckKeeper.PER_ACK_WAIT * 2);
        var orch = mock(DiscussionOrchestrator.class);
        when(orch.lastProgressMillis()).thenAnswer(inv -> System.currentTimeMillis());
        when(orch.orchestrate(anyString(), anyString(), anyString(), any(), any(), anyLong())).thenAnswer(inv -> {
            assertTrue(seen.await(10, java.util.concurrent.TimeUnit.SECONDS), "acknowledged through two ack waits");
            return new DiscussionOrchestrator.OrchestrateResult("t1", "answer");
        });
        var consumer = coordinatorConsumer(orch);
        consumer.ackWait = Duration.ofMillis(30);
        Message msg = validRequestMessage();
        doAnswer(inv -> {
            seen.countDown();
            return null;
        }).when(msg).inProgress();

        consumer.processMessage(msg);

        verify(msg, atLeast(AckKeeper.PER_ACK_WAIT * 2)).inProgress();
        verify(msg, times(1)).ackSync(any(Duration.class));
        verify(msg, never()).nak();
        verify(msg, never()).term();
    }

    // A coordinator that is alive but whose discussion moves no more is wedged: its request goes
    // back to the queue, and it is not acknowledged when the stuck discussion finally returns.
    @Test
    void processMessageReturnsAWedgedDiscussionsRequestAndDoesNotAckIt() throws Exception {
        var returned = new java.util.concurrent.CountDownLatch(1);
        var orch = mock(DiscussionOrchestrator.class);
        when(orch.lastProgressMillis()).thenReturn(0L); // never moves
        when(orch.orchestrate(anyString(), anyString(), anyString(), any(), any(), anyLong())).thenAnswer(inv -> {
            assertTrue(returned.await(10, java.util.concurrent.TimeUnit.SECONDS), "the queue got the request back");
            return new DiscussionOrchestrator.OrchestrateResult("t1", "late answer");
        });
        var consumer = coordinatorConsumer(orch);
        consumer.ackWait = Duration.ofMillis(20);
        Message msg = validRequestMessage();
        doAnswer(inv -> {
            returned.countDown();
            return null;
        }).when(msg).nak();

        consumer.processMessage(msg);

        verify(msg, times(1)).nak();
        verify(msg, never()).ackSync(any(Duration.class));
        verify(msg, never()).ack();
        verify(msg, never()).term();
    }

    // The discussion is cut short (it throws) after the keeper returned the request: the request is
    // another coordinator's, so it is neither returned again nor dead-lettered.
    @Test
    void processMessageDoesNotNakOrTermAWedgedRequestWhoseDiscussionThrows() throws Exception {
        var orch = mock(DiscussionOrchestrator.class);
        when(orch.lastProgressMillis()).thenReturn(0L);
        when(orch.orchestrate(anyString(), anyString(), anyString(), any(), any(), anyLong())).thenAnswer(inv -> {
            try {
                new java.util.concurrent.CountDownLatch(1).await(10, java.util.concurrent.TimeUnit.SECONDS);
            } catch (InterruptedException e) {
                throw new IllegalStateException("the discussion was cut short", e);
            }
            return null;
        });
        var consumer = coordinatorConsumer(orch);
        consumer.ackWait = Duration.ofMillis(20);
        Message msg = validRequestMessage();

        consumer.processMessage(msg);

        verify(msg, times(1)).nak();
        verify(msg, never()).term();
        verify(msg, never()).ackSync(any(Duration.class));
        verify(msg, never()).ack();
        assertFalse(Thread.currentThread().isInterrupted(), "the spent interrupt does not reach the next request");
    }

    // After the request goes back to the queue this pod stops working on it: the keeper ends the
    // local discussion at once instead of leaving it to the watchdog's ceiling.
    @Test
    void processMessageEndsTheLocalDiscussionOfAWedgedRequest() throws Exception {
        var ended = new java.util.concurrent.CountDownLatch(1);
        var orch = mock(DiscussionOrchestrator.class);
        when(orch.lastProgressMillis()).thenReturn(0L);
        when(orch.orchestrate(anyString(), anyString(), anyString(), any(), any(), anyLong())).thenAnswer(inv -> {
            try {
                new java.util.concurrent.CountDownLatch(1).await(10, java.util.concurrent.TimeUnit.SECONDS);
                return new DiscussionOrchestrator.OrchestrateResult("t1", "late");
            } catch (InterruptedException e) {
                ended.countDown();
                Thread.currentThread().interrupt();
                return null;
            }
        });
        var consumer = coordinatorConsumer(orch);
        consumer.ackWait = Duration.ofMillis(20);
        Message msg = validRequestMessage();

        consumer.processMessage(msg);

        assertTrue(ended.await(0, java.util.concurrent.TimeUnit.SECONDS), "the discussion was interrupted, not left to run");
        verify(msg, times(1)).nak();
        verify(msg, never()).ackSync(any(Duration.class));
        assertFalse(Thread.currentThread().isInterrupted());
    }

    @Test
    void processMessageStopsAcknowledgingOnceTheRequestIsDone() throws Exception {
        var orch = mock(DiscussionOrchestrator.class);
        when(orch.orchestrate(anyString(), anyString(), anyString(), any(), any(), anyLong()))
                .thenReturn(new DiscussionOrchestrator.OrchestrateResult("t1", "answer"));
        var consumer = coordinatorConsumer(orch);
        consumer.ackWait = Duration.ofSeconds(60);
        Message msg = validRequestMessage();

        consumer.processMessage(msg);

        // The keeper beats every 20 s here, so nothing is sent before it is closed: a request that
        // is done leaves no beat scheduled.
        verify(msg, never()).inProgress();
        verify(msg, times(1)).ackSync(any(Duration.class));
    }

    // A pod stopping cuts the discussion short with an exception, not a null: the request still goes
    // back at once, and the stop is not counted against it (no dead-letter).
    @Test
    void processMessageReturnsTheRequestWhenShutdownMakesTheDiscussionThrow() throws Exception {
        var orch = mock(DiscussionOrchestrator.class);
        when(orch.orchestrate(anyString(), anyString(), anyString(), any(), any(), anyLong())).thenAnswer(inv -> {
            Thread.currentThread().interrupt();
            throw new IllegalStateException("interrupted");
        });
        var consumer = coordinatorConsumer(orch);
        Message msg = validRequestMessage();
        when(msg.metaData()).thenThrow(new IllegalStateException("no meta"));

        try {
            consumer.processMessage(msg);
        } finally {
            Thread.interrupted();
        }

        verify(msg, times(1)).nak();
        verify(msg, never()).term();
        verify(msg, never()).ackSync(any(Duration.class));
    }

    // The in-progress rhythm follows the AckWait the operator set on the consumer that was bound.
    @Test
    void theAckWaitIsReadFromTheBoundConsumer() throws Exception {
        var provider = mock(NatsConnectionProvider.class);
        var conn = mock(io.nats.client.Connection.class);
        var js = mock(io.nats.client.JetStream.class);
        var sub = mock(io.nats.client.JetStreamSubscription.class);
        var info = mock(io.nats.client.api.ConsumerInfo.class);
        var config = io.nats.client.api.ConsumerConfiguration.builder().ackWait(Duration.ofSeconds(45)).build();
        when(info.getConsumerConfiguration()).thenReturn(config);
        when(sub.getConsumerInfo()).thenReturn(info);
        when(provider.getConnection()).thenReturn(conn);
        when(provider.scope()).thenReturn(CrewScope.of("ns-a", "crew-x"));
        when(conn.jetStream()).thenReturn(js);
        when(js.subscribe(isNull(), any(io.nats.client.PullSubscribeOptions.class))).thenReturn(sub);
        var consumer = new RequestQueueConsumer(provider, mock(DiscussionOrchestrator.class), props());
        assertEquals(Duration.ofMinutes(1), consumer.ackWait, "until the consumer has been read");

        consumer.createSubscription();

        assertEquals(Duration.ofSeconds(45), consumer.ackWait);
    }

    private static DiscussionOrchestrator orchestratorThatThrows() {
        var orch = mock(DiscussionOrchestrator.class);
        when(orch.orchestrate(anyString(), anyString(), anyString(), any(), any(), anyLong()))
                .thenThrow(new RuntimeException("orchestrate boom"));
        return orch;
    }

    private static RequestQueueConsumer coordinatorConsumer(DiscussionOrchestrator orch) {
        var nats = mock(NatsConnectionProvider.class);
        var props = mock(AgentProperties.class);
        var discuss = mock(AgentProperties.Discuss.class);
        when(props.discuss()).thenReturn(discuss);
        when(discuss.coordinator()).thenReturn(true);
        when(props.crew()).thenReturn(Optional.of("demo"));
        return new RequestQueueConsumer(nats, orch, props);
    }

    private static Message validRequestMessage() {
        Message msg = mock(Message.class);
        when(msg.getData()).thenReturn(
                "{\"message\":\"hi\",\"conversationId\":\"c1\",\"crew\":\"demo\"}"
                        .getBytes(StandardCharsets.UTF_8));
        return msg;
    }
}
