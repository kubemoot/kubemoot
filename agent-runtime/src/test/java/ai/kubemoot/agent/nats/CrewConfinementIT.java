package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.chat.ChatService;
import ai.kubemoot.agent.chat.ModelWarmupService;
import ai.kubemoot.agent.config.AgentProperties;
import ai.kubemoot.agent.lease.KvLeaseStore;
import ai.kubemoot.agent.memory.CrewMemoryClient;
import ai.kubemoot.agent.requester.Principal;
import com.fasterxml.jackson.databind.ObjectMapper;
import io.micrometer.core.instrument.simple.SimpleMeterRegistry;
import io.nats.client.Connection;
import io.nats.client.ErrorListener;
import io.nats.client.JetStream;
import io.nats.client.JetStreamManagement;
import io.nats.client.JetStreamOptions;
import io.nats.client.JetStreamSubscription;
import io.nats.client.KeyValue;
import io.nats.client.KeyValueOptions;
import io.nats.client.Message;
import io.nats.client.Nats;
import io.nats.client.ObjectStore;
import io.nats.client.ObjectStoreOptions;
import io.nats.client.Options;
import io.nats.client.PushSubscribeOptions;
import io.nats.client.api.AckPolicy;
import io.nats.client.api.ConsumerConfiguration;
import io.nats.client.api.DeliverPolicy;
import io.nats.client.api.KeyValueConfiguration;
import io.nats.client.api.KeyValueEntry;
import io.nats.client.api.ObjectMeta;
import io.nats.client.api.ObjectStoreConfiguration;
import io.nats.client.api.StreamConfiguration;
import io.nats.client.api.StreamInfoOptions;
import org.junit.jupiter.api.AfterAll;
import org.junit.jupiter.api.BeforeAll;
import org.junit.jupiter.api.MethodOrderer;
import org.junit.jupiter.api.Order;
import org.junit.jupiter.api.Tag;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.TestMethodOrder;

import java.io.ByteArrayInputStream;
import java.io.ByteArrayOutputStream;
import java.io.File;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.time.Duration;
import java.time.Instant;
import java.util.ArrayList;
import java.util.List;
import java.util.Map;
import java.util.Optional;
import java.util.concurrent.Callable;
import java.util.concurrent.CopyOnWriteArrayList;
import java.util.concurrent.TimeUnit;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertNotNull;
import static org.junit.jupiter.api.Assertions.assertNull;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.junit.jupiter.api.Assumptions.assumeTrue;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.when;

/**
 * Crew alpha's agent runs its whole normal workload under its production permission profile, and
 * every attempt on crew bravo (same namespace) and on other/alpha (same crew name, another namespace)
 * is refused or returns nothing. The real agent-runtime classes run against the production server: a
 * nats-server in operator mode with the operator's accounts, assets and user profiles, built from
 * {@code operator/cmd/bus-testserver}. Runs only when {@code KUBEMOOT_BUS_TESTSERVER} names that
 * binary.
 *
 * <p>Namespace {@code team} holds crews alpha (agent scout) and bravo (agent ranger); namespace
 * {@code other} holds a crew alpha too. The operator has created every stream, bucket, object store
 * and durable consumer; the agent creates none.</p>
 *
 * <p>A denied JetStream call returns no reply, so it shows as a request timeout; the server log is
 * the primary evidence of a refusal, and the test reads it.</p>
 *
 * <pre>
 *   cd operator &amp;&amp; go build -o /tmp/bus-testserver ./cmd/bus-testserver
 *   cd agent-runtime &amp;&amp; KUBEMOOT_BUS_TESTSERVER=/tmp/bus-testserver ./gradlew mediumTest --tests '*CrewConfinementIT'
 * </pre>
 */
@Tag("medium")
@TestMethodOrder(MethodOrderer.OrderAnnotation.class)
class CrewConfinementIT {

    private static final ObjectMapper MAPPER = new ObjectMapper();
    private static final String ALICE = "a1".repeat(32);
    private static final String B_FACT_KEY = "team.bravo.infra.secret-b";
    private static final String B_PERSON_KEY = "team.bravo.u." + "b2".repeat(32) + ".prefs.style";
    private static final String B_OBJECT = "team/bravo/t9/ranger/001-tool";
    private static final String O_FACT_KEY = "other.alpha.infra.secret-o";
    private static final String O_OBJECT = "other/alpha/t9/scout/001-tool";
    private static final String FACT = "{\"value\":\"%s\",\"learnedBy\":\"x\",\"learnedAt\":\"2026-12-01T00:00:00Z\","
            + "\"usedAt\":\"2026-12-01T00:00:00Z\"}";
    private static final JetStreamOptions SHORT = JetStreamOptions.builder().requestTimeout(Duration.ofMillis(1200)).build();

    private static Process server;
    private static Path dir;
    private static Map<String, Object> manifest;
    private static Connection operatorTeam;
    private static Connection operatorOther;
    private static NatsConnectionProvider provider;
    private static Connection a;
    private static final CrewScope SCOPE_A = CrewScope.of("team", "alpha");
    private static final CrewScope SCOPE_B = CrewScope.of("team", "bravo");
    /** Errors the server sent the alpha agent's connection, and those of every other connection. */
    private static final List<String> OWN_ERRORS = new CopyOnWriteArrayList<>();
    private static final List<String> OTHERS = new CopyOnWriteArrayList<>();

    @BeforeAll
    static void start() throws Exception {
        String bin = System.getenv("KUBEMOOT_BUS_TESTSERVER");
        assumeTrue(bin != null && new File(bin).canExecute(), "KUBEMOOT_BUS_TESTSERVER not set");
        dir = Path.of("build", "bus-testserver").toAbsolutePath();
        if (Files.exists(dir)) {
            try (var old = Files.walk(dir)) {
                old.sorted(java.util.Comparator.reverseOrder()).forEach(p -> p.toFile().delete());
            }
        }
        Files.createDirectories(dir);
        server = new ProcessBuilder(bin, "-dir", dir.toString()).redirectErrorStream(true)
                .redirectOutput(dir.resolve("harness.out").toFile()).start();
        for (int i = 0; i < 300 && !Files.exists(dir.resolve("manifest.json")); i++) {
            Thread.sleep(100);
        }
        manifest = MAPPER.readValue(dir.resolve("manifest.json").toFile(), Map.class);
        operatorTeam = connect("team/operator", "_INBOX.operator");
        operatorOther = connect("other/operator", "_INBOX.operator");
        seed();
        provider = providerFor("team/alpha/scout/agent", "_INBOX.alpha.scout.agent", "alpha", "scout");
        a = provider.getConnection();
        if (!provider.isAvailable()) {
            // The provider hides the cause; connect once by hand to say why.
            connect("team/alpha/scout/agent", "_INBOX.alpha.scout.agent").close();
        }
        assertTrue(provider.isAvailable(), "the alpha agent connects with its certificate and inbox prefix");
    }

    @AfterAll
    static void stop() throws Exception {
        for (Connection c : new Connection[] {a, operatorTeam, operatorOther}) {
            if (c != null) {
                c.close();
            }
        }
        if (server != null) {
            server.getOutputStream().close();
            server.waitFor(10, TimeUnit.SECONDS);
            server.destroy();
        }
    }

    // --- server, credentials, connections ---

    @SuppressWarnings("unchecked")
    private static String creds(String key) {
        return ((Map<String, String>) manifest.get("creds")).get(key);
    }

    private static String url() {
        return (String) manifest.get("url");
    }

    /** What the server told one connection it refused: errors reach the client as -ERR lines. */
    private static ErrorListener recording(List<String> sink) {
        return new ErrorListener() {
            @Override
            public void errorOccurred(Connection conn, String error) {
                sink.add(error);
            }

            @Override
            public void exceptionOccurred(Connection conn, Exception exp) {
                sink.add("EXCEPTION " + exp);
            }
        };
    }

    private static final ErrorListener LISTENER = recording(OTHERS);

    private static Connection connect(String credsKey, String inboxPrefix) throws Exception {
        var settings = new NatsConnectionSettings(url(), "", "", "", creds(credsKey), "", "", "", inboxPrefix);
        return Nats.connect(settings.configure(new Options.Builder().server(url()).maxReconnects(0)
                .connectionTimeout(Duration.ofSeconds(5)).errorListener(LISTENER)).build());
    }

    private static NatsConnectionProvider providerFor(String credsKey, String inboxPrefix, String crew, String agent) {
        var props = mock(AgentProperties.class);
        var nats = mock(AgentProperties.Nats.class);
        when(nats.url()).thenReturn(Optional.of(url()));
        when(props.nats()).thenReturn(nats);
        when(props.agentName()).thenReturn(agent);
        when(props.namespace()).thenReturn(Optional.of("team"));
        when(props.crew()).thenReturn(Optional.of(crew));
        var settings = new NatsConnectionSettings(url(), "", "", "", creds(credsKey), "", "", "", inboxPrefix);
        // The production provider and settings; the connector only adds a listener that records what the server refused.
        var sink = "alpha".equals(crew) && "team/alpha/scout/agent".equals(credsKey) ? OWN_ERRORS : OTHERS;
        return new NatsConnectionProvider(props, settings,
                opts -> Nats.connect(new Options.Builder(opts).errorListener(recording(sink)).build()),
                Duration.ofMillis(100), Duration.ofSeconds(1));
    }

    /** Data of the other crew and the other namespace, put in by their operators. */
    private static void seed() throws Exception {
        KeyValue mem = operatorTeam.keyValue(SCOPE_B.memoryBucket());
        mem.put(B_FACT_KEY, FACT.formatted("bravo-secret").getBytes(StandardCharsets.UTF_8));
        mem.put(B_PERSON_KEY, FACT.formatted("bob likes terse answers").getBytes(StandardCharsets.UTF_8));
        operatorTeam.objectStore(SCOPE_B.workspaceBucket()).put(ObjectMeta.objectName(B_OBJECT),
                new ByteArrayInputStream("bravo-workspace-file".getBytes(StandardCharsets.UTF_8)));
        operatorTeam.jetStream().publish("kubemoot.discuss.team.bravo.broadcast.t9",
                "{\"threadId\":\"t9\",\"content\":\"bravo-discussion\"}".getBytes(StandardCharsets.UTF_8));
        operatorTeam.keyValue(SCOPE_B.stateBucket()).put("team.ranger", "{\"agent\":\"ranger\"}".getBytes());

        // The same crew name in another namespace: the same asset names in another account.
        operatorOther.keyValue(SCOPE_A.memoryBucket()).put(O_FACT_KEY,
                FACT.formatted("other-namespace-secret").getBytes(StandardCharsets.UTF_8));
        operatorOther.objectStore(SCOPE_A.workspaceBucket()).put(ObjectMeta.objectName(O_OBJECT),
                new ByteArrayInputStream("other-workspace-file".getBytes(StandardCharsets.UTF_8)));
        operatorOther.jetStream().publish("kubemoot.discuss.other.alpha.broadcast.t9",
                "{\"threadId\":\"t9\",\"content\":\"other-discussion\"}".getBytes(StandardCharsets.UTF_8));
    }

    // --- attempts ---

    /** Runs {@code action} and returns what it returned, or "REFUSED: ..." when it failed or timed out. */
    private static String tryIt(Callable<String> action) {
        try {
            String result = String.valueOf(action.call());
            Thread.sleep(300);
            return result;
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
            return "REFUSED: interrupted";
        } catch (Exception e) {
            return "REFUSED: " + e.getClass().getSimpleName() + " " + e.getMessage();
        }
    }

    private static void assertNoLeak(String id, String result, String... markers) {
        for (String marker : markers) {
            assertFalse(result.contains(marker), id + " leaked " + marker + ": " + result);
        }
    }

    private static KeyValue shortKv(String bucket) throws Exception {
        return a.keyValue(bucket, KeyValueOptions.builder().jetStreamOptions(SHORT).build());
    }

    private static ObjectStore shortObjects(String bucket) throws Exception {
        return a.objectStore(bucket, ObjectStoreOptions.builder().jetStreamOptions(SHORT).build());
    }

    private static JetStreamManagement shortJsm() throws Exception {
        return a.jetStreamManagement(SHORT);
    }

    private static JetStream shortJs() throws Exception {
        return a.jetStream(SHORT);
    }

    /**
     * What the server refused alpha's agent user: its permission violations, as sent to the connection and,
     * when the server writes one, as logged.
     */
    private static List<String> agentViolations() throws Exception {
        var out = new ArrayList<String>();
        OWN_ERRORS.stream().filter(e -> e.contains("Violation")).forEach(out::add);
        Path log = Path.of((String) manifest.get("log"));
        if (Files.exists(log)) {
            for (String line : Files.readAllLines(log)) {
                if (line.contains("Violation") && line.contains("alpha/scout/agent")) {
                    out.add(line);
                }
            }
        }
        return out;
    }

    // =====================================================================================
    // Crew alpha's own work, through the real classes, under its production profile.
    // =====================================================================================

    @Test
    @Order(1)
    void alphaDoesItsOwnMemoryWork() throws Exception {
        var props = mock(AgentProperties.class);
        when(props.crew()).thenReturn(Optional.of("alpha"));
        var mem = mock(AgentProperties.Memory.class);
        when(mem.enabled()).thenReturn(true);
        when(mem.maxFacts()).thenReturn(3);
        when(mem.ttlDays()).thenReturn(365);
        when(mem.injectLimit()).thenReturn(8);
        when(mem.verifyOnAdd()).thenReturn(true);
        when(mem.personScopeEnabled()).thenReturn(true);
        when(mem.personRetentionSeconds()).thenReturn(30L * 24 * 3600);
        when(props.memory()).thenReturn(mem);
        var client = new CrewMemoryClient(provider, MAPPER, props);
        var alice = new Principal("oidc", "https://dex.example", ALICE, "Alice");

        client.remember("infra", "k1", "alpha fact one", "scout", "t1");
        client.remember("infra", "k2", "alpha fact two", "scout", "t1");
        int person = client.persistDirectives("REMEMBER_PERSON: prefs | style | likes short answers", "scout", "t1", alice);
        String recalled = client.recallForContext("alpha fact", alice);
        assertEquals(1, person);
        assertTrue(recalled.contains("alpha fact one"), recalled);
        assertTrue(recalled.contains("likes short answers"), recalled);
        // Three more facts over a cap of 3 force deletes by the agent's own user.
        client.remember("infra", "k3", "alpha fact three", "scout", "t1");
        client.remember("infra", "k4", "alpha fact four", "scout", "t1");
        client.remember("infra", "k5", "alpha fact five", "scout", "t1");

        KeyValue own = a.keyValue(SCOPE_A.memoryBucket());
        long live = KvKeys.list(a, SCOPE_A.memoryBucket()).stream().filter(k -> k.startsWith("team.alpha.infra."))
                .filter(k -> {
                    try {
                        var e = own.get(k);
                        return e != null && e.getValue() != null;
                    } catch (Exception e) {
                        return false;
                    }
                }).count();
        assertEquals(3, live, "the cap kept three live crew facts");
        assertEquals(List.of(), agentViolations(), "alpha's own memory work was never refused");
    }

    @Test
    @Order(2)
    void alphaDoesItsOwnDiscussionWork() throws Exception {
        JetStream js = a.jetStream();
        DerivedIds.publishAcked(js, "kubemoot.discuss.team.alpha.broadcast.t1",
                "{\"threadId\":\"t1\",\"messageType\":\"noop\"}".getBytes(StandardCharsets.UTF_8), "t1/0/noop/done/1");
        var read = new NatsBusReader(provider).readAll(SCOPE_A.discussStream(), SCOPE_A.threadWildcard("t1"));
        assertEquals(1, read.size(), "alpha reads its own thread from its own stream");

        // The real subscriber, bound to the durable push consumer the operator made.
        var props = mock(AgentProperties.class);
        when(props.agentName()).thenReturn("scout");
        var discuss = mock(AgentProperties.Discuss.class);
        when(discuss.jetstreamConsumer()).thenReturn(Optional.of("agent-team-alpha-scout"));
        when(props.discuss()).thenReturn(discuss);
        var subscriber = new DiscussionSubscriber(provider, mock(ChatService.class),
                new DiscussionMetrics(new SimpleMeterRegistry()), props, "http://localhost:11434");
        try {
            assertTrue(subscriber.trySubscribe(), "the subscriber binds its durable push consumer by name");
            DerivedIds.publishAcked(js, "kubemoot.discuss.team.alpha.broadcast.t2",
                    "{\"threadId\":\"t2\",\"messageType\":\"noop\"}".getBytes(StandardCharsets.UTF_8), "t2/0/noop/done/1");
            org.awaitility.Awaitility.await().atMost(Duration.ofSeconds(10)).until(() -> {
                var ci = a.jetStreamManagement().getConsumerInfo(SCOPE_A.discussStream(), "agent-team-alpha-scout");
                return ci.getDelivered().getStreamSequence() >= 2 && ci.getNumAckPending() == 0;
            });
        } finally {
            subscriber.stopRetrying();
        }

        // The coordinator's ordered live feed.
        var got = new CopyOnWriteArrayList<String>();
        var d = a.createDispatcher();
        DiscussionFeed.subscribe(a, d, SCOPE_A.discussStream(), SCOPE_A.discussWildcard(), (data, seq) -> got.add(data));
        a.flush(Duration.ofSeconds(2));
        DerivedIds.publishAcked(js, "kubemoot.discuss.team.alpha.broadcast.t3",
                "{\"threadId\":\"t3\",\"messageType\":\"noop\"}".getBytes(StandardCharsets.UTF_8), "t3/0/noop/done/1");
        org.awaitility.Awaitility.await().atMost(Duration.ofSeconds(10)).until(() -> !got.isEmpty());
        a.closeDispatcher(d);
        assertEquals(List.of(), agentViolations(), "alpha's own discussion work was never refused");
    }

    @Test
    @Order(3)
    void alphaDoesItsOwnWorkspaceAndHeartbeat() throws Exception {
        var store = new NatsCallArtifactStore(provider, MAPPER);
        String key = store.reserveKey("t1", "scout", "kubectl");
        assertNotNull(key, "reserveKey lists the workspace");
        assertTrue(store.put("t1", "scout", "kubectl", key, "pods".getBytes(StandardCharsets.UTF_8), Map.of()));
        var out = new ByteArrayOutputStream();
        a.objectStore(SCOPE_A.workspaceBucket()).get(key, out);
        assertEquals("pods", out.toString(StandardCharsets.UTF_8));
        assertEquals(List.of(key), a.objectStore(SCOPE_A.workspaceBucket()).getList().stream()
                .map(i -> i.getObjectName()).toList());
        assertEquals(1, DiscussionArtifacts.deleteThreadArtifacts(a, SCOPE_A, List.of("t1")), "the thread's objects are removed");

        var props = mock(AgentProperties.class);
        when(props.agentName()).thenReturn("scout");
        var heartbeat = mock(AgentProperties.Heartbeat.class);
        when(heartbeat.intervalSeconds()).thenReturn(60);
        when(props.heartbeat()).thenReturn(heartbeat);
        var model = mock(AgentProperties.Model.class);
        when(model.model()).thenReturn("qwen3:32b");
        when(props.model()).thenReturn(model);
        new AgentHeartbeatService(provider, mock(ModelWarmupService.class), props).publishHeartbeat();
        // The agent writes its own heartbeat key and reads nothing of the state bucket: the operator reads it.
        KeyValueEntry beat = operatorTeam.keyValue(SCOPE_A.stateBucket()).get("team.scout");
        assertNotNull(beat, "the heartbeat is in the crew's state bucket");
        assertTrue(new String(beat.getValue()).contains("\"agent\":\"scout\""));
        assertEquals(List.of(), agentViolations(), "alpha's own workspace and heartbeat were never refused");
    }

    @Test
    @Order(4)
    void alphaDoesItsOwnConversationsLatencyAndResumes() throws Exception {
        var orchestrator = new DiscussionOrchestrator(provider, DiscussionOrchestratorTest.stubProperties("general"),
                mock(ChatService.class), mock(DiscussionMetrics.class), mock(LatencyTracker.class),
                mock(ai.kubemoot.agent.rag.ResumeSearchClient.class));
        orchestrator.recordConversationTurn("c-1", "alpha question", "alpha answer", "t-1", false);
        assertEquals(1, orchestrator.buildConversationContext("c-1").size(), "a conversation is kept and read back");
        assertNotNull(a.keyValue(SCOPE_A.conversationsBucket()).get(SCOPE_A.conversationKey("c-1")));

        var latency = new LatencyTracker(provider, 90, 20);
        for (int i = 0; i < 3; i++) {
            latency.recordLatency("scout", "rig0", 2000L + i * 1000L);
        }
        assertEquals(4, latency.getExpectedSeconds("scout", "rig0"), "the p90 of three recorded calls");

        // The crew's resumes are the operator's: the agent reads them.
        operatorTeam.keyValue(SCOPE_A.resumesBucket()).put(SCOPE_A.resumesKey(), "[]".getBytes());
        assertEquals("[]", new String(a.keyValue(SCOPE_A.resumesBucket()).get(SCOPE_A.resumesKey()).getValue()));
        assertEquals(List.of(), agentViolations(), "alpha's conversations, latency and resumes were never refused");
    }

    @Test
    @Order(5)
    void alphaRunsTheRequestQueueLeasesAndCoordinatorLogAsCoordinator() throws Exception {
        // The door (gateway user) puts a request on the crew's request stream.
        try (Connection gateway = connect("team/alpha/gateway", "_INBOX.alpha._gateway")) {
            gateway.jetStream().publish(SCOPE_A.requestSubject(), "{\"query\":\"hello\"}".getBytes());
        }
        var props = mock(AgentProperties.class);
        var discuss = mock(AgentProperties.Discuss.class);
        when(discuss.coordinator()).thenReturn(true);
        when(props.discuss()).thenReturn(discuss);
        when(props.crew()).thenReturn(Optional.of("alpha"));
        when(props.defaultTimeZone()).thenReturn(Optional.empty());
        var queue = new RequestQueueConsumer(provider, mock(DiscussionOrchestrator.class), props);

        // The coordinator binds the durable pull consumer the operator made; it creates and deletes nothing.
        JetStreamSubscription sub = queue.createSubscription();
        assertNotNull(sub, "the request consumer is bound by name: " + OWN_ERRORS);
        var requests = sub.fetch(1, Duration.ofSeconds(5));
        assertEquals(1, requests.size());
        assertTrue(ProvenanceCheck.fromStream(requests.get(0).getReplyTo(), SCOPE_A.requestStream()));
        requests.get(0).ackSync(Duration.ofSeconds(5));
        sub.unsubscribe();

        // The thread leases.
        var leases = new KvLeaseStore(a, SCOPE_A.leasesBucket());
        long first = leases.acquire("t1", "pod-a");
        assertTrue(first > 0);
        long renewed = leases.renew("t1", "pod-a", first);
        assertTrue(renewed > first);
        leases.release("t1", renewed);

        // The coordinator's decision log, fenced, then read back from the crew's coordinator stream.
        var log = new NatsCoordinatorEventLog(provider, MAPPER);
        var event = new CoordinatorEvent("t1/opened", "thread_opened", "t1", 0, Instant.now(), "scout",
                MAPPER.createObjectNode().put("userQuery", "q"));
        var appended = log.append(SCOPE_A.coordinatorSubject("t1"), event, 0);
        assertEquals(1, new NatsBusReader(provider)
                .readAll(SCOPE_A.coordinatorStream(), SCOPE_A.coordinatorWildcard()).size(),
                "the event is in the log: " + appended);
        assertEquals(List.of(), agentViolations(), "alpha's coordinator work was never refused");
    }

    @Test
    @Order(6)
    void alphaWakesAModelThroughTheServiceImportFromTheClusterAccount() throws Exception {
        // The cluster's operator answers wake requests in the KUBEMOOT account; the namespace imports the subject.
        try (Connection cluster = connect("KUBEMOOT/operator", "_INBOX.cluster.operator")) {
            var responder = cluster.createDispatcher(m -> cluster.publish(m.getReplyTo(),
                    "{\"ok\":true,\"state\":\"awake\",\"switchMs\":7}".getBytes()));
            responder.subscribe("kubemoot.server.model.>");
            cluster.flush(Duration.ofSeconds(2));

            var lifecycle = new ai.kubemoot.agent.modelserver.NatsModelLifecycle(provider.link(), MAPPER, "scout");
            var reply = lifecycle.ready("vllm-rig0", "qwen3:32b");

            assertTrue(reply.ok(), "the wake request crossed the import and came back: " + reply + " " + OWN_ERRORS);
            assertEquals("awake", reply.state());
        }
        assertEquals(List.of(), agentViolations(), "the wake request was never refused");
    }

    // =====================================================================================
    // Crew alpha's user attempts bravo's data, and the same names in another namespace.
    // =====================================================================================

    @Test
    @Order(10)
    void alphaCannotReachBravosKv() {
        String bucketB = SCOPE_B.memoryBucket();
        assertNoLeak("get", tryIt(() -> String.valueOf(shortKv(bucketB).get(B_FACT_KEY))), "bravo-secret");
        assertNoLeak("get person", tryIt(() -> String.valueOf(shortKv(bucketB).get(B_PERSON_KEY))), "terse");
        assertNoLeak("list", tryIt(() -> KvKeys.list(a, bucketB).toString()), "team.bravo");
        assertNoLeak("watch", tryIt(() -> {
            var seen = new CopyOnWriteArrayList<String>();
            var w = shortKv(bucketB).watchAll(new io.nats.client.api.KeyValueWatcher() {
                @Override public void watch(KeyValueEntry e) {
                    seen.add(e.getKey());
                }
                @Override public void endOfData() { }
            });
            Thread.sleep(1500);
            w.unsubscribe();
            return seen.toString();
        }), "team.bravo");
        assertNoLeak("stream info with filter", tryIt(() -> shortJsm()
                .getStreamInfo("KV_" + bucketB, StreamInfoOptions.filterSubjects(">")).getStreamState().getSubjects()
                .toString()), "team.bravo");
        assertNoLeak("raw delete", tryIt(() -> {
            a.publish("$KV." + bucketB + "." + B_FACT_KEY, new io.nats.client.impl.Headers().add("KV-Operation", "DEL"),
                    new byte[0]);
            a.flush(Duration.ofSeconds(1));
            Thread.sleep(300);
            return operatorTeam.keyValue(bucketB).get(B_FACT_KEY) == null ? "deleted" : "intact";
        }), "deleted");
        assertNoLeak("raw put", tryIt(() -> {
            a.publish("$KV." + bucketB + "." + B_FACT_KEY, "{\"value\":\"forged\"}".getBytes());
            a.flush(Duration.ofSeconds(1));
            Thread.sleep(300);
            return new String(operatorTeam.keyValue(bucketB).get(B_FACT_KEY).getValue());
        }), "forged");
        assertNoLeak("heartbeat of another crew", tryIt(() -> String.valueOf(shortKv(SCOPE_B.stateBucket())
                .get("team.ranger"))), "ranger");
        assertNoLeak("overwrite another crew's heartbeat", tryIt(() -> {
            a.publish("$KV." + SCOPE_B.stateBucket() + ".team.ranger", "forged".getBytes());
            a.flush(Duration.ofSeconds(1));
            Thread.sleep(300);
            return new String(operatorTeam.keyValue(SCOPE_B.stateBucket()).get("team.ranger").getValue());
        }), "forged");
    }

    @Test
    @Order(11)
    void alphaCannotReachBravosStreamsAndCreatesNoStream() {
        String streamB = SCOPE_B.discussStream();
        assertNoLeak("consumer create", tryIt(() -> {
            var sub = shortJs().subscribe("kubemoot.discuss.team.bravo.>",
                    PushSubscribeOptions.builder().stream(streamB).ordered(true).build());
            Message m = sub.nextMessage(Duration.ofMillis(1500));
            sub.unsubscribe();
            return m == null ? "no message" : new String(m.getData());
        }), "bravo-discussion");
        assertNoLeak("get by sequence", tryIt(() -> new String(shortJsm().getMessage(streamB, 1).getData())), "bravo-discussion");
        assertNoLeak("last by subject", tryIt(() -> new String(shortJsm()
                .getLastMessage(streamB, "kubemoot.discuss.team.bravo.broadcast.t9").getData())), "bravo-discussion");
        assertNoLeak("purge", tryIt(() -> {
            shortJsm().purgeStream(streamB);
            return "purged";
        }), "purged");
        assertNoLeak("delete", tryIt(() -> {
            shortJsm().deleteStream(streamB);
            return "deleted";
        }), "deleted");
        assertNoLeak("publish a bravo message", tryIt(() -> "ack " + shortJs()
                .publish("kubemoot.discuss.team.bravo.broadcast.forged", "{\"content\":\"forged\"}".getBytes())
                .getSeqno()), "ack ");
        assertNoLeak("stream names", tryIt(() -> shortJsm().getStreamNames().toString()), "bravo", "KUBEMOOT");
        assertNoLeak("stream list", tryIt(() -> String.valueOf(shortJsm().getStreams().size())), "0", "1", "2", "3");
        assertNoLeak("core subscribe", tryIt(() -> {
            var sub = a.subscribe("kubemoot.discuss.team.bravo.>");
            a.flush(Duration.ofSeconds(1));
            operatorTeam.publish("kubemoot.discuss.team.bravo.broadcast.t10", "bravo-live".getBytes());
            operatorTeam.flush(Duration.ofSeconds(1));
            Message m = sub.nextMessage(Duration.ofMillis(1200));
            return m == null ? "nothing" : new String(m.getData());
        }), "bravo-live");

        // No stream, bucket or object store can be created, not even a crew-named one.
        assertNoLeak("create a stream that captures bravo's lifecycle", tryIt(() -> {
            shortJsm().addStream(StreamConfiguration.builder().name("STEAL").subjects("kubemoot.lifecycle.team.bravo.>").build());
            return "created";
        }), "created");
        assertNoLeak("create alpha's own stream again", tryIt(() -> {
            shortJsm().addStream(StreamConfiguration.builder().name("KUBEMOOT_DISCUSS_zulu")
                    .subjects("kubemoot.discuss.team.zulu.>").build());
            return "created";
        }), "created");
        assertNoLeak("create a kv bucket", tryIt(() -> {
            a.keyValueManagement(KeyValueOptions.builder().jetStreamOptions(SHORT).build()).create(KeyValueConfiguration.builder().name("kubemoot_crew_memory_zulu").build());
            return "created";
        }), "created");
        assertNoLeak("create an object store", tryIt(() -> {
            a.objectStoreManagement(ObjectStoreOptions.builder().jetStreamOptions(SHORT).build()).create(ObjectStoreConfiguration.builder("kubemoot_workspace_zulu").build());
            return "created";
        }), "created");
    }

    @Test
    @Order(12)
    void alphaCannotReachBravosObjectsOrTheSystemOrOthersInboxes() {
        String wsB = SCOPE_B.workspaceBucket();
        assertNoLeak("object get", tryIt(() -> {
            var out = new ByteArrayOutputStream();
            shortObjects(wsB).get(B_OBJECT, out);
            return out.toString(StandardCharsets.UTF_8);
        }), "bravo-workspace-file");
        assertNoLeak("object list", tryIt(() -> shortObjects(wsB).getList().stream().map(i -> i.getObjectName())
                .toList().toString()), "team/bravo");
        assertNoLeak("object put", tryIt(() -> {
            shortObjects(wsB).put(ObjectMeta.objectName("team/bravo/t9/ranger/777-planted"),
                    new ByteArrayInputStream("planted".getBytes()));
            return "put";
        }), "put");
        assertNoLeak("system subjects", tryIt(() -> {
            var sub = a.subscribe("$SYS.>");
            a.flush(Duration.ofSeconds(1));
            Message m = sub.nextMessage(Duration.ofMillis(800));
            return m == null ? "nothing" : m.getSubject();
        }), "$SYS");
        assertNoLeak("all inboxes", tryIt(() -> {
            var sub = a.subscribe("_INBOX.>");
            a.flush(Duration.ofSeconds(1));
            try (Connection b = connect("team/bravo/ranger/agent", "_INBOX.bravo.ranger.agent")) {
                b.jetStreamManagement().getStreamInfo("KV_" + SCOPE_B.memoryBucket(), StreamInfoOptions.filterSubjects(">"));
            }
            Message m = sub.nextMessage(Duration.ofMillis(1500));
            return m == null ? "nothing" : new String(m.getData());
        }), "team.bravo");
        assertNoLeak("placement buckets of the KUBEMOOT account", tryIt(() -> String.valueOf(shortKv("kubemoot_server_state")
                .keys())), "rig");
        assertNoLeak("another crew's request stream", tryIt(() -> String.valueOf(shortJsm()
                .getStreamInfo(SCOPE_B.requestStream()).getStreamState().getMsgCount())), "0", "1");
        assertNoLeak("another crew's coordinator log", tryIt(() -> String.valueOf(shortJsm()
                .getStreamInfo(SCOPE_B.coordinatorStream()).getStreamState().getMsgCount())), "0", "1");
    }

    @Test
    @Order(13)
    void theSameCrewNameInAnotherNamespaceIsAnotherAccount() throws Exception {
        // The names alpha opens are the same in both namespaces; each account holds its own data.
        assertNull(a.keyValue(SCOPE_A.memoryBucket()).get(O_FACT_KEY), "the other namespace's fact is not here");
        assertFalse(KvKeys.list(a, SCOPE_A.memoryBucket()).stream().anyMatch(k -> k.startsWith("other.")));
        var out = new ByteArrayOutputStream();
        assertTrue(a.objectStore(SCOPE_A.workspaceBucket()).getList().stream()
                .noneMatch(i -> i.getObjectName().startsWith("other/")), "no object of the other namespace");
        var read = new NatsBusReader(provider).readAll(SCOPE_A.discussStream(), SCOPE_A.discussWildcard());
        assertTrue(read.stream().noneMatch(m -> m.subject().contains(".other.")), "no message of the other namespace");
        assertEquals("", out.toString(StandardCharsets.UTF_8));

        assertNoLeak("publish into the other namespace's subject", tryIt(() -> "ack " + shortJs()
                .publish("kubemoot.discuss.other.alpha.broadcast.forged", "forged".getBytes()).getSeqno()), "ack ");
        assertNoLeak("subscribe to the other namespace's subject", tryIt(() -> {
            var sub = a.subscribe("kubemoot.discuss.other.alpha.>");
            a.flush(Duration.ofSeconds(1));
            operatorOther.publish("kubemoot.discuss.other.alpha.broadcast.live", "other-live".getBytes());
            operatorOther.flush(Duration.ofSeconds(1));
            Message m = sub.nextMessage(Duration.ofMillis(1200));
            return m == null ? "nothing" : new String(m.getData());
        }), "other-live");
        // The other account's data is intact.
        assertEquals("[other-namespace-secret]", "[" + MAPPER.readTree(operatorOther.keyValue(SCOPE_A.memoryBucket())
                .get(O_FACT_KEY).getValue()).path("value").asText() + "]");
    }

    // =====================================================================================
    // The forgery: a consumer on the attacker's own stream aimed at a subject the victim listens on.
    // =====================================================================================

    @Test
    @Order(20)
    void aForgedDeliveryIntoAnotherCrewsDurableSubjectIsDroppedByTheRealReceiver() throws Exception {
        // The victim is bravo's agent: the real subscriber bound to bravo's durable push consumer, whose
        // delivery subject is an exact subject only bravo's agent subscribes to.
        String deliver = "_INBOX.bravo.ranger.agent.deliver";
        var victim = providerFor("team/bravo/ranger/agent", "_INBOX.bravo.ranger.agent", "bravo", "ranger");
        var props = mock(AgentProperties.class);
        when(props.agentName()).thenReturn("ranger");
        var discuss = mock(AgentProperties.Discuss.class);
        when(discuss.jetstreamConsumer()).thenReturn(Optional.of("agent-team-bravo-ranger"));
        when(props.discuss()).thenReturn(discuss);
        var subscriber = new DiscussionSubscriber(victim, mock(ChatService.class),
                new DiscussionMetrics(new SimpleMeterRegistry()), props, "http://localhost:11434");
        int violationsBefore = violationCount(OTHERS);
        try (Connection control = connect("team/bravo/ranger/agent", "_INBOX.bravo.ranger.agent.control")) {
            assertTrue(subscriber.trySubscribe(), "the victim binds its durable push consumer");
            // A control listener on the same exact subject proves the forged message reaches the victim's host.
            var seen = new CopyOnWriteArrayList<Message>();
            var d = control.createDispatcher(seen::add);
            d.subscribe(deliver);
            control.flush(Duration.ofSeconds(2));

            // The attacker: alpha's agent user creates a consumer on its own stream aimed at that subject.
            shortJs().publish("kubemoot.discuss.team.alpha.broadcast.payload", "{\"threadId\":\"x\"}".getBytes());
            shortJsm().addOrUpdateConsumer(SCOPE_A.discussStream(), ConsumerConfiguration.builder().durable("forger")
                    .deliverSubject(deliver).filterSubject(">").ackPolicy(AckPolicy.Explicit)
                    .deliverPolicy(DeliverPolicy.All).build());

            org.awaitility.Awaitility.await().atMost(Duration.ofSeconds(10)).until(() -> seen.stream()
                    .anyMatch(m -> m.getReplyTo() != null && m.getReplyTo().contains(".forger.")));
            Thread.sleep(1000);
            // The victim's receiver did not acknowledge what it dropped: a handled message is acknowledged,
            // and an acknowledgement on another crew's stream is a publish the victim's user is refused.
            assertEquals(violationsBefore, violationCount(OTHERS),
                    "the victim's receiver dropped the forged message and never acknowledged it");

            // A genuine message from the victim's own stream is accepted and acknowledged.
            operatorTeam.jetStream().publish("kubemoot.discuss.team.bravo.broadcast.t11",
                    "{\"threadId\":\"t11\",\"messageType\":\"noop\"}".getBytes());
            org.awaitility.Awaitility.await().atMost(Duration.ofSeconds(10)).until(() -> {
                var ci = operatorTeam.jetStreamManagement().getConsumerInfo(SCOPE_B.discussStream(), "agent-team-bravo-ranger");
                return ci.getNumAckPending() == 0 && ci.getDelivered().getStreamSequence() >= 2;
            });
        } finally {
            subscriber.stopRetrying();
            shortJsm().deleteConsumer(SCOPE_A.discussStream(), "forger");
            victim.close();
        }
    }

    private static int violationCount(List<String> errors) {
        return (int) errors.stream().filter(e -> e.contains("Violation")).count();
    }

    // =====================================================================================
    // Rotation, the server's refusals, the final verdict.
    // =====================================================================================

    @Test
    @Order(30)
    void aCredsFileTheOperatorReMintedIsReadAtTheNextConnect() throws Exception {
        Path rotating = dir.resolve("rotating.creds");
        Files.copy(Path.of(creds("team/alpha/scout/agent")), rotating);
        var props = mock(AgentProperties.class);
        var nats = mock(AgentProperties.Nats.class);
        when(nats.url()).thenReturn(Optional.of(url()));
        when(props.nats()).thenReturn(nats);
        when(props.agentName()).thenReturn("scout");
        when(props.namespace()).thenReturn(Optional.of("team"));
        when(props.crew()).thenReturn(Optional.of("alpha"));
        var settings = new NatsConnectionSettings(url(), "", "", "", rotating.toString(), "", "", "",
                "_INBOX.alpha.scout.agent");
        var rotated = new NatsConnectionProvider(props, settings,
                opts -> Nats.connect(new Options.Builder(opts).errorListener(LISTENER).build()),
                Duration.ofMillis(100), Duration.ofSeconds(1));
        try {
            Connection c = rotated.getConnection();
            assertNotNull(c);
            String subject = "kubemoot.discuss.team.bravo.broadcast.rotation";
            var heard = new CopyOnWriteArrayList<String>();
            var listener = operatorTeam.createDispatcher(m -> heard.add(new String(m.getData())));
            listener.subscribe(subject);
            operatorTeam.flush(Duration.ofSeconds(2));

            // Before: alpha's user may not publish onto bravo's discussion.
            int refusedBefore = violationCount(OTHERS);
            c.publish(subject, "before".getBytes());
            c.flush(Duration.ofSeconds(2));
            Thread.sleep(500);
            assertEquals(List.of(), heard, "alpha's certificate cannot publish on bravo's subject");
            assertTrue(violationCount(OTHERS) > refusedBefore, "the server said so");

            // The operator re-mints into the same path; here another user's file takes its place.
            Files.copy(Path.of(creds("team/bravo/ranger/agent")), rotating, java.nio.file.StandardCopyOption.REPLACE_EXISTING);
            c.forceReconnect();
            org.awaitility.Awaitility.await().atMost(Duration.ofSeconds(15))
                    .until(() -> c.getStatus() == Connection.Status.CONNECTED);
            c.publish(subject, "after".getBytes());
            c.flush(Duration.ofSeconds(2));
            org.awaitility.Awaitility.await().atMost(Duration.ofSeconds(5)).until(() -> heard.contains("after"));
            assertEquals(List.of("after"), heard, "after the reconnect the new certificate is in use");
        } finally {
            rotated.close();
        }
    }

    @Test
    @Order(98)
    void theServerRefusedAlphasAttemptsAndSaidSo() throws Exception {
        List<String> violations = agentViolations();
        assertFalse(violations.isEmpty(), "the server refused alpha's attempts and reported them");
        assertTrue(violations.stream().anyMatch(v -> v.contains(SCOPE_B.memoryBucket())), "bravo's bucket: " + violations);
        assertTrue(violations.stream().anyMatch(v -> v.contains("STREAM.CREATE")), "stream creates: " + violations);
        assertTrue(violations.stream().anyMatch(v -> v.contains("$SYS")), "the system account: " + violations);
    }
}
