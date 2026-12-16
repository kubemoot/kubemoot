package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.tracing.AgentTrace;
import ai.kubemoot.agent.logging.LogContent;
import ai.kubemoot.agent.requester.Principal;
import ai.kubemoot.agent.requester.Requester;
import ai.kubemoot.agent.config.AgentProperties;
import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import io.nats.client.Connection;
import io.nats.client.JetStreamApiException;
import io.nats.client.JetStreamSubscription;
import io.nats.client.Message;
import io.nats.client.PullSubscribeOptions;
import io.quarkus.runtime.ShutdownEvent;
import io.quarkus.runtime.StartupEvent;
import jakarta.enterprise.context.ApplicationScoped;
import jakarta.enterprise.event.Observes;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

import java.io.IOException;
import java.time.Duration;
import java.time.Instant;
import java.time.format.DateTimeParseException;
import java.util.concurrent.atomic.AtomicBoolean;

/**
 * FIFO discussion request consumer via NATS JetStream pull subscription.
 *
 * Activated only on coordinator agents (KUBEMOOT_DISCUSS_COORDINATOR=true).
 * Pulls one request at a time from the crew's request stream (KUBEMOOT_REQUEST_<crew>), processes it
 * via the DiscussionOrchestrator, acks on completion, then pulls the next.
 *
 * Different crews have separate consumers (request-{namespace}-{crew}, see
 * {@link CrewScope#requestConsumer()}), so crews on different GPUs, and the same crew
 * name in different namespaces, process in parallel while requests within one crew
 * are serialized.
 */
@ApplicationScoped
public class RequestQueueConsumer {

    private static final Logger log = LoggerFactory.getLogger(RequestQueueConsumer.class);
    private static final ObjectMapper mapper = new ObjectMapper();
    private static final Duration POLL_TIMEOUT = Duration.ofSeconds(30);
    // Confirmed-ack timeout: ackSync waits this long for the server to confirm, so a
    // dropped ack can't silently leave the (maxAckPending=1) slot occupied.
    private static final Duration ACK_CONFIRM_TIMEOUT = Duration.ofSeconds(5);
    // How long the queue waits to hear about a request before it offers it again. The operator sets it on the
    // durable consumer and the bind reads it back, so this is only the value to use until it has been read.
    private static final Duration DEFAULT_ACK_WAIT = Duration.ofMinutes(1);
    // How long the shutdown waits for the consumer thread to hand its request back before the connection closes.
    private static final long SHUTDOWN_HAND_BACK_MILLIS = 5_000;
    // A request that keeps failing is dead-lettered after this many deliveries so one
    // poison request can never block the crew's FIFO queue.
    private static final int MAX_DELIVER = 3;
    // With leases: how long a replica that does not hold the pump lease waits before it asks again.
    private static final long PUMP_RETRY_MILLIS = 5_000;
    // Backoff before recreating the subscription after a consume-loop error.
    private static final long ERROR_RETRY_BACKOFF_MS = 10_000;

    private final NatsConnectionProvider natsProvider;
    private final DiscussionOrchestrator orchestrator;
    private final boolean coordinator;
    private final String crew;
    private final String defaultTimeZone;

    // Visible for testing.
    long pumpRetryMillis = PUMP_RETRY_MILLIS;

    // The consumer's AckWait, read from the consumer when it is bound; in-progress acknowledgements follow it.
    // Visible for testing.
    volatile Duration ackWait = DEFAULT_ACK_WAIT;

    private final AtomicBoolean shutdown = new AtomicBoolean(false);
    private Thread consumerThread;

    public RequestQueueConsumer(
            NatsConnectionProvider natsProvider,
            DiscussionOrchestrator orchestrator,
            AgentProperties properties
    ) {
        this.natsProvider = natsProvider;
        this.orchestrator = orchestrator;
        this.coordinator = properties.discuss().coordinator();
        this.crew = properties.crew().orElse(null);
        this.defaultTimeZone = properties.defaultTimeZone().orElse(null);
    }

    void onStart(@Observes StartupEvent event) {
        if (!coordinator) {
            log.debug("Not a coordinator — request queue consumer disabled");
            return;
        }
        if (crew == null || crew.isEmpty()) {
            log.info("No crew configured — request queue consumer disabled");
            return;
        }
        if (!natsProvider.isConfigured()) {
            log.info("NATS not configured — request queue consumer disabled");
            return;
        }

        CrewScope scope = natsProvider.scope();
        consumerThread = new Thread(this::consumeLoop, "request-queue-" + crew);
        consumerThread.setDaemon(true);
        consumerThread.start();
        log.info("Request queue consumer starting: crew={}, consumer={}", crew, scope.requestConsumer());
    }

    void onShutdown(@Observes ShutdownEvent event) {
        shutdown.set(true);
        if (consumerThread != null) {
            consumerThread.interrupt();
            handBack(consumerThread);
        }
    }

    // Waits for the consumer thread to return the request it holds (a nak) while the connection is still
    // open. The wait ends when the thread does; the limit only keeps a stuck thread from holding the shutdown.
    private static void handBack(Thread thread) {
        try {
            thread.join(SHUTDOWN_HAND_BACK_MILLIS);
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
        }
    }

    private void consumeLoop() {
        JetStreamSubscription subscription = null;
        boolean interrupted = false;

        while (!shutdown.get() && !interrupted) {
            try {
                subscription = pollOnce(subscription);
            } catch (InterruptedException e) {
                Thread.currentThread().interrupt();
                interrupted = true;
            } catch (Exception e) {
                log.warn("Request queue error: {} - retrying in 10s", LogContent.reason(e));
                subscription = null;
                interrupted = !backOff();
            }
        }
        if (interrupted) {
            Thread.currentThread().interrupt();
        }
        log.info("Request queue consumer stopped: crew={}", crew);
    }

    /** Fetch and process at most one message; returns the subscription to reuse, or null when none could be created. */
    private JetStreamSubscription pollOnce(JetStreamSubscription current) throws Exception {
        if (!pumping(current)) {
            return null;
        }
        JetStreamSubscription subscription = current;
        if (subscription == null) {
            subscription = createSubscription();
            if (subscription == null) {
                Thread.sleep(POLL_TIMEOUT.toMillis());
                return null;
            }
        }

        // fetch() issues a fresh pull and collects up to the batch within the
        // timeout, returning a finite list. It replaces the hand-rolled
        // pull(1)+nextMessage pattern, which could stall after the first
        // message and silently stop delivering (observed wedge).
        // See [[Discussion Request Pump Can Wedge a Crew]].
        String stream = natsProvider.scope().requestStream();
        for (Message msg : subscription.fetch(1, POLL_TIMEOUT)) {
            // The ack reply names the request stream; anything else is not from the crew's door.
            if (ProvenanceCheck.acceptFromStream(msg, stream, "Request queue")) {
                processMessage(msg);
            }
        }
        return subscription;
    }

    /**
     * With leases, only the replica that holds the crew's pump lease pulls requests, and it alone
     * resets the durable consumer when it takes the lease over: the other replicas wait and watch,
     * so they never delete the consumer out from under the one that works. A request goes to the
     * pump and the pump's replica owns the thread it starts. Without leases this is always true.
     */
    // Visible for testing.
    boolean pumping(JetStreamSubscription current) throws InterruptedException {
        if (holdsPump()) {
            return true;
        }
        if (current != null) {
            current.unsubscribe();
        }
        Thread.sleep(pumpRetryMillis);
        return false;
    }

    // Visible for testing. True when this replica holds (or just took) the crew's pump lease; always true without leases.
    boolean holdsPump() {
        return orchestrator.leases().acquire(CoordinatorLeases.PUMP);
    }

    /** Sleep out the error backoff; false when interrupted. */
    private boolean backOff() {
        try {
            Thread.sleep(ERROR_RETRY_BACKOFF_MS);
            return true;
        } catch (InterruptedException ie) {
            Thread.currentThread().interrupt();
            return false;
        }
    }

    /**
     * Binds the crew's durable pull consumer, which the operator creates (filter on the crew's request
     * subject, one message in flight). The coordinator creates and deletes nothing: when the consumer is
     * not there yet the bind fails and the loop waits and asks again.
     */
    // Visible for testing.
    JetStreamSubscription createSubscription() {
        Connection conn = natsProvider.getConnection();
        if (conn == null) return null;

        CrewScope scope = natsProvider.scope();
        String consumerName = scope.requestConsumer();
        String stream = scope.requestStream();
        try {
            JetStreamSubscription sub = conn.jetStream().subscribe(null, PullSubscribeOptions.bind(stream, consumerName));
            ackWait = ackWaitOf(sub);
            log.info("Bound the request queue: stream={}, consumer={}, ackWait={}", stream, consumerName, ackWait);
            return sub;
        } catch (JetStreamApiException | IOException e) {
            log.warn("The request consumer {} of {} is not available yet: {}", consumerName, stream, LogContent.reason(e));
            return null;
        }
    }

    // The AckWait the operator set on the bound consumer; the default when the server does not say.
    private static Duration ackWaitOf(JetStreamSubscription sub) {
        try {
            var info = sub.getConsumerInfo();
            Duration wait = info == null ? null : info.getConsumerConfiguration().getAckWait();
            return wait == null || wait.isZero() || wait.isNegative() ? DEFAULT_ACK_WAIT : wait;
        } catch (Exception e) {
            log.warn("Could not read the request consumer's AckWait ({}); using {}", LogContent.reason(e), DEFAULT_ACK_WAIT);
            return DEFAULT_ACK_WAIT;
        }
    }

    // Visible for testing.
    void processMessage(Message msg) {
        RequestMessage request;
        try {
            request = parseRequest(msg.getData());
        } catch (Exception e) {
            // An unparseable message will NEVER parse on redelivery. Terminate it
            // (dead-letter) so it cannot block the FIFO queue or redeliver forever.
            log.error("Discarding unparseable request (term, delivery {}): {}",
                    deliveredCount(msg), LogContent.reason(e));
            safeTerm(msg);
            return;
        }

        // The keeper returns the request if its discussion wedges, and then interrupts this thread so
        // the discussion here ends too. It is kept out here so the catch below can ask it.
        Thread worker = Thread.currentThread();
        AckKeeper keeper = AckKeeper.start(msg, ackWait, orchestrator::lastProgressMillis, worker::interrupt);
        try {
            log.info("Processing queued request: conversationId={}, crew={}",
                    request.conversationId(), request.crew());

            // orchestrate() is bounded by the orchestrator's watchdog: it always
            // returns within the hard ceiling (force-closing a stuck discussion),
            // so the consumer thread can never block here indefinitely.
            // The request's stream sequence ties it to the thread it starts, so a request handed
            // again after a restart finds that thread instead of starting another.
            // The question's trace context, from the request message, parents the discussion's spans.
            DiscussionOrchestrator.OrchestrateResult result;
            try (var ignored = AgentTrace.extract(msg.getHeaders()).makeCurrent();
                 var alive = keeper) {
                result = orchestrate(request, msg);
            }
            if (returnedAsWedged(keeper, request)) {
                return;
            }
            // An interrupted orchestrate() returns null; one that finished returns a result
            // and is acked even when shutdown began meanwhile, so it is not answered twice.
            if (result == null && stopping()) {
                release(msg, request.conversationId());
                return;
            }
            ackConfirmed(msg);

            log.info("Completed queued request: conversationId={}", request.conversationId());
        } catch (Exception e) {
            keeper.close();
            if (returnedAsWedged(keeper, request)) {
                return;
            }
            if (stopping()) {
                // The discussion was cut short by this pod stopping, not by the request: hand it to the next
                // coordinator at once, and never count the stop against the request's deliveries.
                release(msg, request.conversationId());
                return;
            }
            log.error("Failed to process queued request: conversationId={}, error={}",
                    request.conversationId(), LogContent.reason(e));
            // Bounded redelivery: a request that keeps failing is dead-lettered so one
            // poison request can't wedge the crew. A normal transient first failure
            // (delivery 1..MAX_DELIVER-1) is left to redeliver via ackWait. When the
            // delivery count is UNKNOWN (0, from a metadata error) we also dead-letter:
            // orchestrate has already failed and we cannot count retries, so terminating
            // is safer than risking a redelivery loop (the server-side maxDeliver is the
            // ultimate cap, but don't rely on it alone).
            long delivered = deliveredCount(msg);
            if (delivered == 0 || delivered >= MAX_DELIVER) {
                log.error("Request dead-lettered (term, delivery={}): conversationId={}",
                        delivered, request.conversationId());
                safeTerm(msg);
            }
        }
    }

    // True when the keeper found the discussion stuck and returned the request, after the keeper is
    // closed (so the answer is final). The request is another coordinator's now: acknowledging,
    // returning or terminating it here would drop or duplicate it. The keeper interrupted this thread
    // to end the local discussion; that interrupt is spent, so it is cleared unless the pod is stopping.
    private boolean returnedAsWedged(AckKeeper keeper, RequestMessage request) {
        if (!keeper.wedged()) {
            return false;
        }
        if (!shutdown.get()) {
            Thread.interrupted();
        }
        log.warn("Request was returned to the queue as wedged: conversationId={}", request.conversationId());
        return true;
    }

    // Confirmed ack: wait for the server to acknowledge so a dropped ack can't leave
    // the maxAckPending=1 slot occupied (which would stall the queue until ackWait).
    // Falls back to a best-effort async ack if the sync confirmation itself fails.
    // Visible for testing.
    static void ackConfirmed(Message msg) {
        try {
            msg.ackSync(ACK_CONFIRM_TIMEOUT);
        } catch (Exception e) {
            log.warn("ackSync failed ({}) - falling back to async ack", LogContent.reason(e));
            try {
                msg.ack();
            } catch (Exception ex) {
                log.warn("async ack also failed: {}", LogContent.reason(ex));
            }
        }
    }

    // A person's question takes the overload without a request id; a call from another crew carries one.
    private DiscussionOrchestrator.OrchestrateResult orchestrate(RequestMessage request, Message msg) {
        if (request.requestId() == null || request.requestId().isBlank()) {
            return orchestrator.orchestrate(request.message(), request.conversationId(), request.crew(),
                    arrivedRequester(request), request.principal(), streamSequence(msg));
        }
        return orchestrator.orchestrate(request.message(), request.conversationId(), request.crew(),
                arrivedRequester(request), request.principal(), request.requestId(), streamSequence(msg));
    }

    // True when this pod is shutting down: orchestrate() returned because the shutdown
    // interrupted it, not because the discussion finished.
    private boolean stopping() {
        return shutdown.get() || Thread.currentThread().isInterrupted();
    }

    // Hands an unfinished request back to the queue so the coordinator that replaces
    // this pod takes it at once. Acking it here would drop the question: its thread
    // never closes and the asker waits for an answer that no coordinator is writing.
    private static void release(Message msg, String conversationId) {
        log.info("Shutting down mid-discussion; returning request to the queue: conversationId={}", conversationId);
        try {
            msg.nak();
        } catch (Exception e) {
            log.warn("Failed to return the request to the queue ({}); it redelivers when its ack wait runs out", e.getMessage());
        }
    }

    private static void safeTerm(Message msg) {
        try {
            msg.term();
        } catch (Exception e) {
            log.warn("Failed to term poison message: {}", LogContent.reason(e));
        }
    }

    // Visible for testing. The message's sequence in the request stream; 0 when it cannot be read.
    static long streamSequence(Message msg) {
        try {
            return msg.metaData().streamSequence();
        } catch (Exception e) {
            return 0L;
        }
    }

    // Visible for testing.
    static long deliveredCount(Message msg) {
        try {
            return msg.metaData().deliveredCount();
        } catch (Exception e) {
            return 0L;
        }
    }

    /**
     * The asker with the date fixed as of when the question arrived: the moment the gateway queued
     * it, so a request handed again after a restart keeps its date; the clock now when the message
     * names no readable time.
     */
    // Visible for testing
    Requester arrivedRequester(RequestMessage request) {
        return Requester.arrived(request.requester(), defaultTimeZone, arrivalOf(request.timestamp()));
    }

    private static Instant arrivalOf(String timestamp) {
        try {
            return Instant.parse(timestamp);
        } catch (DateTimeParseException | NullPointerException e) {
            return Instant.now();
        }
    }

    // Visible for testing
    static RequestMessage parseRequest(byte[] data) throws IOException {
        JsonNode node = mapper.readTree(data);
        return new RequestMessage(
                node.path("message").asText(),
                node.path("conversationId").asText(),
                node.path("crew").asText(),
                node.path("timestamp").asText(),
                node.path("use_rag").asBoolean(true),
                node.path("use_tools").asBoolean(true),
                Requester.fromJson(node).orElse(null),
                Principal.fromJson(node.get(Principal.METADATA_KEY)).orElse(null),
                textOrNull(node.get("requestId"))
        );
    }

    record RequestMessage(
            String message,
            String conversationId,
            String crew,
            String timestamp,
            boolean useRag,
            boolean useTools,
            Requester requester,
            Principal principal,
            String requestId
    ) {
        RequestMessage(String message, String conversationId, String crew, String timestamp,
                       boolean useRag, boolean useTools, Requester requester) {
            this(message, conversationId, crew, timestamp, useRag, useTools, requester, null, null);
        }

        RequestMessage(String message, String conversationId, String crew, String timestamp,
                       boolean useRag, boolean useTools, Requester requester, Principal principal) {
            this(message, conversationId, crew, timestamp, useRag, useTools, requester, principal, null);
        }
    }

    private static String textOrNull(JsonNode node) {
        return node != null && node.isTextual() && !node.asText().isBlank() ? node.asText() : null;
    }
}
