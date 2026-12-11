package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.config.AgentProperties;
import io.nats.client.Connection;
import io.nats.client.JetStreamSubscription;
import io.nats.client.Message;
import io.nats.client.Nats;
import io.nats.client.api.AckPolicy;
import io.nats.client.api.ConsumerConfiguration;
import io.nats.client.api.StorageType;
import io.nats.client.api.StreamConfiguration;
import org.junit.jupiter.api.AfterAll;
import org.junit.jupiter.api.BeforeAll;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;

import java.io.File;
import java.net.ServerSocket;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.time.Duration;
import java.util.List;
import java.util.Optional;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicInteger;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.junit.jupiter.api.Assertions.fail;
import static org.junit.jupiter.api.Assumptions.assumeTrue;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.ArgumentMatchers.anyLong;
import static org.mockito.ArgumentMatchers.anyString;
import static org.mockito.ArgumentMatchers.eq;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.when;

/**
 * Against a real nats-server (runs only when NATS_SERVER_BIN points at a binary): the crew's request
 * queue as the operator makes it (one request in flight, a short AckWait). A coordinator that stops
 * holding a request frees the slot when the AckWait runs out, not later; one that is alive and busy
 * keeps the request with in-progress acknowledgements, so it is never offered to another. The
 * consumer's AckWait is a second here so the test runs fast; the assertions are about states (who
 * holds the request, how many times it was offered), not about the clock.
 */
class RequestQueueFailoverIT {

    private static final String NS = "ns";
    private static final String CREW = "crew";
    private static final Duration ACK_WAIT = Duration.ofSeconds(1);
    private static final String REQUEST = "{\"message\":\"hi\",\"conversationId\":\"c1\",\"crew\":\"crew\"}";

    private static Process server;
    private static Path storeDir;
    private static String url;
    private static Connection conn;
    private final CrewScope scope = CrewScope.of(NS, CREW);

    @BeforeAll
    static void start() throws Exception {
        String bin = System.getenv("NATS_SERVER_BIN");
        assumeTrue(bin != null && new File(bin).canExecute(), "NATS_SERVER_BIN not set");
        int port;
        try (ServerSocket s = new ServerSocket(0)) {
            port = s.getLocalPort();
        }
        storeDir = Files.createTempDirectory("nats-request-failover");
        server = new ProcessBuilder(bin, "-js", "-p", String.valueOf(port), "-sd", storeDir.toString())
                .redirectErrorStream(true).redirectOutput(storeDir.resolve("server.log").toFile()).start();
        url = "nats://127.0.0.1:" + port;
        for (int i = 0; i < 50; i++) {
            try {
                conn = Nats.connect(url);
                return;
            } catch (Exception e) {
                if (server.waitFor(100, TimeUnit.MILLISECONDS)) {
                    fail("nats-server exited with " + server.exitValue());
                }
            }
        }
        fail("nats-server did not start");
    }

    @AfterAll
    static void stop() throws Exception {
        if (conn != null) {
            conn.close();
        }
        if (server != null) {
            server.destroy();
            server.waitFor(5, TimeUnit.SECONDS);
        }
    }

    /** A fresh request stream and consumer for each test, configured as the operator does. */
    @BeforeEach
    void freshQueue() throws Exception {
        var jsm = conn.jetStreamManagement();
        try {
            jsm.deleteStream(scope.requestStream());
        } catch (Exception absent) {
            // first test
        }
        jsm.addStream(StreamConfiguration.builder().name(scope.requestStream()).subjects(scope.requestSubject())
                .storageType(StorageType.File).build());
        jsm.addOrUpdateConsumer(scope.requestStream(), ConsumerConfiguration.builder()
                .durable(scope.requestConsumer()).filterSubject(scope.requestSubject())
                .ackPolicy(AckPolicy.Explicit).ackWait(ACK_WAIT).maxAckPending(1).maxDeliver(3).build());
        conn.jetStream().publish(scope.requestSubject(), REQUEST.getBytes(StandardCharsets.UTF_8));
    }

    private RequestQueueConsumer coordinator(DiscussionOrchestrator orchestrator) {
        var provider = mock(NatsConnectionProvider.class);
        when(provider.getConnection()).thenReturn(conn);
        when(provider.scope()).thenReturn(scope);
        var props = mock(AgentProperties.class);
        var discuss = mock(AgentProperties.Discuss.class);
        when(props.discuss()).thenReturn(discuss);
        when(discuss.coordinator()).thenReturn(true);
        when(props.crew()).thenReturn(Optional.of(CREW));
        return new RequestQueueConsumer(provider, orchestrator, props);
    }

    private static Message fetchOne(JetStreamSubscription sub, Duration wait) throws Exception {
        List<Message> got = sub.fetch(1, wait);
        return got.isEmpty() ? null : got.get(0);
    }

    // The first coordinator takes the request and stops without answering or returning it: the next one is
    // offered it as soon as the AckWait runs out and processes it.
    @Test
    void aRequestHeldByAStoppedConsumerIsProcessedByTheNextOne() throws Exception {
        var dead = coordinator(mock(DiscussionOrchestrator.class)).createSubscription();
        var held = fetchOne(dead, Duration.ofSeconds(5));
        assertTrue(held != null, "the first coordinator took the request");
        // ...and it is gone: no ack, no nak, no in-progress.

        var orch = mock(DiscussionOrchestrator.class);
        when(orch.orchestrate(anyString(), anyString(), anyString(), any(), any(), anyLong()))
                .thenReturn(new DiscussionOrchestrator.OrchestrateResult("t1", "answer"));
        var next = coordinator(orch);
        var sub = next.createSubscription();
        assertEquals(ACK_WAIT, next.ackWait, "the next coordinator reads the AckWait from the consumer");

        long begin = System.nanoTime();
        Message offered = null;
        while (offered == null && Duration.ofNanos(System.nanoTime() - begin).compareTo(Duration.ofSeconds(30)) < 0) {
            offered = fetchOne(sub, Duration.ofSeconds(2));
        }
        assertTrue(offered != null, "the request was offered again");
        next.processMessage(offered);

        org.mockito.Mockito.verify(orch).orchestrate(eq("hi"), eq("c1"), eq("crew"), any(), any(), anyLong());
        assertTrue(Duration.ofNanos(System.nanoTime() - begin).compareTo(Duration.ofSeconds(20)) < 0,
                "within a few AckWaits, not the old thirty minutes");
        assertEquals(2, offered.metaData().deliveredCount(), "offered a second time, once");
        assertEquals(0, conn.jetStreamManagement().getConsumerInfo(scope.requestStream(), scope.requestConsumer())
                .getNumAckPending(), "the slot is free");
    }

    // A discussion that runs for several AckWaits is acknowledged as in progress, so a second consumer asking
    // for work in the meantime is never offered the request.
    @Test
    void aLongDiscussionIsNeverOfferedToAnotherConsumer() throws Exception {
        var started = new java.util.concurrent.CountDownLatch(1);
        var finish = new java.util.concurrent.CountDownLatch(1);
        var orch = mock(DiscussionOrchestrator.class);
        when(orch.orchestrate(anyString(), anyString(), anyString(), any(), any(), anyLong())).thenAnswer(inv -> {
            started.countDown();
            finish.await(30, TimeUnit.SECONDS);
            return new DiscussionOrchestrator.OrchestrateResult("t1", "answer");
        });
        // Long but alive: the discussion keeps making progress, so the keeper never returns it.
        when(orch.lastProgressMillis()).thenAnswer(inv -> System.currentTimeMillis());
        var busy = coordinator(orch);
        var busySub = busy.createSubscription();
        Message mine = fetchOne(busySub, Duration.ofSeconds(5));
        assertTrue(mine != null);
        Thread worker = new Thread(() -> busy.processMessage(mine));
        worker.start();
        assertTrue(started.await(5, TimeUnit.SECONDS));

        var other = coordinator(mock(DiscussionOrchestrator.class)).createSubscription();
        var offers = new AtomicInteger();
        long held = ACK_WAIT.toMillis() * 4;
        long begin = System.currentTimeMillis();
        while (System.currentTimeMillis() - begin < held) {
            if (fetchOne(other, Duration.ofMillis(500)) != null) {
                offers.incrementAndGet();
            }
        }
        finish.countDown();
        worker.join(10_000);

        assertEquals(0, offers.get(), "the request stayed with the coordinator working on it");
        assertEquals(0, conn.jetStreamManagement().getConsumerInfo(scope.requestStream(), scope.requestConsumer())
                .getNumAckPending(), "answered and acknowledged at the end");
        assertEquals(1, mine.metaData().deliveredCount(), "delivered once");
    }

    @Test
    void aWedgedDiscussionGoesBackToTheQueueForAnotherConsumer() throws Exception {
        var started = new java.util.concurrent.CountDownLatch(1);
        var orch = mock(DiscussionOrchestrator.class);
        when(orch.orchestrate(anyString(), anyString(), anyString(), any(), any(), anyLong())).thenAnswer(inv -> {
            started.countDown();
            Thread.sleep(ACK_WAIT.toMillis() * 30); // wedged: never returns on its own, never makes progress
            return new DiscussionOrchestrator.OrchestrateResult("t1", "answer");
        });
        when(orch.lastProgressMillis()).thenReturn(0L);
        var stuck = coordinator(orch);
        Message mine = fetchOne(stuck.createSubscription(), Duration.ofSeconds(5));
        assertTrue(mine != null);
        Thread worker = new Thread(() -> stuck.processMessage(mine));
        worker.start();
        assertTrue(started.await(5, TimeUnit.SECONDS));

        var other = coordinator(mock(DiscussionOrchestrator.class)).createSubscription();
        Message again = null;
        long begin = System.currentTimeMillis();
        while (again == null && System.currentTimeMillis() - begin < ACK_WAIT.toMillis() * 10) {
            again = fetchOne(other, Duration.ofMillis(500));
        }
        worker.join(10_000);

        assertTrue(again != null, "the wedged request went back to the queue");
        assertEquals(2, again.metaData().deliveredCount(), "offered once more, to another consumer");
        assertFalse(worker.isAlive(), "the wedged discussion was ended locally");
    }
}
