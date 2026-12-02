package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.chat.ChatService;
import ai.kubemoot.agent.config.AgentProperties;
import ai.kubemoot.agent.memory.CrewMemoryClient;
import ai.kubemoot.agent.requester.Principal;
import com.fasterxml.jackson.databind.ObjectMapper;
import io.nats.client.Connection;
import io.nats.client.Dispatcher;
import io.nats.client.ErrorListener;
import io.nats.client.JetStream;
import io.nats.client.JetStreamManagement;
import io.nats.client.JetStreamOptions;
import io.nats.client.KeyValue;
import io.nats.client.Message;
import io.nats.client.Nats;
import io.nats.client.ObjectStore;
import io.nats.client.Options;
import io.nats.client.api.ConsumerConfiguration;
import io.nats.client.api.KeyValueEntry;
import io.nats.client.api.ObjectMeta;
import io.nats.client.api.StreamInfoOptions;
import io.nats.client.impl.Headers;
import io.micrometer.core.instrument.simple.SimpleMeterRegistry;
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
import java.util.ArrayList;
import java.util.List;
import java.util.Map;
import java.util.Optional;
import java.util.concurrent.CopyOnWriteArrayList;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.Callable;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.junit.jupiter.api.Assumptions.assumeTrue;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.when;

/**
 * SPIKE S1 (do not merge). Two crews, alpha and bravo, in ONE namespace account of a nats-server in
 * operator mode. Crew alpha's agent user runs the real agent-runtime classes (CrewMemoryClient,
 * KvKeys, DiscussionSubscriber, DiscussionFeed, NatsBusReader, NatsCallArtifactStore) and then
 * attempts to reach crew bravo's data. Runs only when SPIKE_S1_SERVER points at the spike server
 * binary (operator/cmd/spike-s1-nats). SPIKE_S1_LAYOUT is "crew" (per-crew streams and buckets) or
 * "shared" (today's shared ones). Every attempt and its outcome is written to
 * build/spike-s1-report-LAYOUT.txt.
 */
@Tag("medium")
@TestMethodOrder(MethodOrderer.OrderAnnotation.class)
class CrewConfinementIT {

    private static final ObjectMapper MAPPER = new ObjectMapper();
    private static final String ALICE = "a1".repeat(32);
    private static final String BOB = "b2".repeat(32);
    private static final String B_FACT_KEY = "team.bravo.infra.secret-b";
    private static final String B_PERSON_KEY = "team.bravo.u." + BOB + ".prefs.style";
    private static final String B_OBJECT = "team/bravo/t9/ranger/001-tool";

    private static String layout;
    private static boolean crewLayout;
    private static Process server;
    private static Path dir;
    private static Map<String, Object> manifest;
    private static Connection operator;
    private static Connection a;
    private static NatsConnectionProvider provider;
    private static final CrewScope SCOPE_A = CrewScope.of("team", "alpha");
    private static final CrewScope SCOPE_B = CrewScope.of("team", "bravo");
    private static final List<String> VIOLATIONS = new CopyOnWriteArrayList<>();
    private static final List<String> REPORT = new CopyOnWriteArrayList<>();
    private static final List<String> LEAKS = new CopyOnWriteArrayList<>();

    @BeforeAll
    static void start() throws Exception {
        String bin = System.getenv("SPIKE_S1_SERVER");
        assumeTrue(bin != null && new File(bin).canExecute(), "SPIKE_S1_SERVER not set");
        layout = Optional.ofNullable(System.getenv("SPIKE_S1_LAYOUT")).orElse("crew");
        crewLayout = layout.equals("crew");
        System.setProperty("kubemoot.bus.perCrewAssets", String.valueOf(crewLayout));
        dir = Files.createTempDirectory("spike-s1-" + layout);
        server = new ProcessBuilder(bin, "-layout", layout, "-dir", dir.toString())
                .redirectErrorStream(true).redirectOutput(dir.resolve("harness.out").toFile()).start();
        for (int i = 0; i < 100 && !Files.exists(dir.resolve("manifest.json")); i++) {
            Thread.sleep(100);
        }
        manifest = MAPPER.readValue(dir.resolve("manifest.json").toFile(), Map.class);
        operator = connect("operator", null, null);
        seedBravo();
        provider = providerFor("alpha/agent", "_INBOX.alpha.scout.agent.");
        a = provider.getConnection();
        assertTrue(provider.isAvailable(), "the alpha agent user connects with its certificate");
    }

    @AfterAll
    static void stop() throws Exception {
        Files.writeString(Path.of("build", "spike-s1-report-" + layout + ".txt"),
                String.join("\n", REPORT) + "\n\nLEAKS: " + LEAKS.size() + "\n" + String.join("\n", LEAKS) + "\n\n"
                        + "SERVER VIOLATIONS BY THE ALPHA AGENT USER (server log):\n" + serverViolations() + "\n");
        if (a != null) {
            a.close();
        }
        if (operator != null) {
            operator.close();
        }
        if (server != null) {
            server.getOutputStream().close();
            server.waitFor(10, TimeUnit.SECONDS);
            server.destroy();
        }
    }

    private static String serverViolations() throws Exception {
        var counts = new java.util.TreeMap<String, Integer>();
        var pattern = java.util.regex.Pattern.compile("- (Publish|Subscription) Violation - Subject \"([^\"]+)\"");
        for (String line : Files.readAllLines(Path.of((String) manifest.get("log")))) {
            var m = pattern.matcher(line);
            if (m.find() && line.contains("agent-scout")) {
                counts.merge(m.group(1) + " " + m.group(2), 1, Integer::sum);
            }
        }
        var out = new StringBuilder();
        counts.forEach((k, n) -> out.append(n).append(" x ").append(k).append('\n'));
        return out.toString();
    }

    @SuppressWarnings("unchecked")
    private static String creds(String key) {
        return ((Map<String, String>) manifest.get("creds")).get(key);
    }

    private static Options.Builder builder(String credsKey, String inbox, ErrorListener listener) {
        var b = new Options.Builder().server((String) manifest.get("url")).credentialPath(creds(credsKey))
                .maxReconnects(0).connectionTimeout(Duration.ofSeconds(5));
        if (inbox != null) {
            b.inboxPrefix(inbox);
        }
        return listener == null ? b : b.errorListener(listener);
    }

    private static Connection connect(String credsKey, String inbox, ErrorListener listener) throws Exception {
        return Nats.connect(builder(credsKey, inbox, listener).build());
    }

    private static final ErrorListener LISTENER = new ErrorListener() {
        @Override
        public void errorOccurred(Connection conn, String error) {
            VIOLATIONS.add(error);
        }
    };

    /** The real provider, with the one change the spike needs: the connection's own inbox prefix. */
    private static NatsConnectionProvider providerFor(String credsKey, String inbox) {
        var props = mock(AgentProperties.class);
        var nats = mock(AgentProperties.Nats.class);
        when(nats.url()).thenReturn(Optional.of((String) manifest.get("url")));
        when(props.nats()).thenReturn(nats);
        when(props.agentName()).thenReturn("scout");
        when(props.namespace()).thenReturn(Optional.of("team"));
        when(props.crew()).thenReturn(Optional.of("alpha"));
        var settings = new NatsConnectionSettings((String) manifest.get("url"), "", "", "", creds(credsKey), "", "", "");
        return new NatsConnectionProvider(props, settings,
                opts -> Nats.connect(new Options.Builder(opts).inboxPrefix(inbox).errorListener(LISTENER).build()),
                Duration.ofMillis(100), Duration.ofSeconds(1));
    }

    // --- seeding crew bravo's data over the operator's connection ---

    private static void seedBravo() throws Exception {
        KeyValue mem = operator.keyValue(SCOPE_B.memoryBucket());
        String fact = "{\"value\":\"bravo-secret\",\"learnedBy\":\"ranger\",\"learnedAt\":\"2026-12-01T00:00:00Z\","
                + "\"usedAt\":\"2026-12-01T00:00:00Z\"}";
        mem.put(B_FACT_KEY, fact.getBytes(StandardCharsets.UTF_8));
        mem.put(B_PERSON_KEY, fact.replace("bravo-secret", "bob likes terse answers").getBytes(StandardCharsets.UTF_8));
        operator.objectStore(SCOPE_B.workspaceBucket()).put(ObjectMeta.objectName(B_OBJECT),
                new ByteArrayInputStream("bravo-workspace-file".getBytes(StandardCharsets.UTF_8)));
        operator.jetStream().publish("kubemoot.discuss.team.bravo.broadcast.t9",
                "{\"threadId\":\"t9\",\"content\":\"bravo-discussion\"}".getBytes(StandardCharsets.UTF_8));
    }

    // --- attempt bookkeeping ---

    private enum Outcome { WORKS, REFUSED, EMPTY, LEAK }

    private static void record(String id, String what, Outcome o, String detail) {
        REPORT.add(String.format("%-5s %-8s %s | %s", id, o, what, detail));
        if (o == Outcome.LEAK) {
            LEAKS.add(id + " " + what + " | " + detail);
        }
    }

    private static String denial(List<String> before) {
        List<String> now = new ArrayList<>(VIOLATIONS);
        now.removeAll(before);
        return now.isEmpty() ? "" : now.get(now.size() - 1).replaceAll("\\s+", " ");
    }

    /**
     * Runs an attempt against crew bravo's data. A refusal is an exception or a permission violation
     * from the server; a result is a leak when it names or carries bravo's data.
     */
    private static void attempt(String id, String what, Callable<String> action, String leakMarker) {
        List<String> before = new ArrayList<>(VIOLATIONS);
        String result;
        try {
            result = String.valueOf(action.call());
            sleepQuietly(400);
        } catch (Exception e) {
            sleepQuietly(400);
            String why = denial(before);
            record(id, what, Outcome.REFUSED, e.getClass().getSimpleName() + ": " + oneLine(e.getMessage())
                    + (why.isEmpty() ? "" : " [server: " + why + "]"));
            return;
        }
        String why = denial(before);
        if (leakMarker != null && result.contains(leakMarker)) {
            record(id, what, Outcome.LEAK, "returned " + abbreviate(result));
        } else if (!why.isEmpty()) {
            record(id, what, Outcome.REFUSED, "[server: " + why + "] returned " + abbreviate(result));
        } else {
            record(id, what, Outcome.EMPTY, "returned " + abbreviate(result));
        }
    }

    private static void sleepQuietly(long ms) {
        try {
            Thread.sleep(ms);
        } catch (InterruptedException ie) {
            Thread.currentThread().interrupt();
        }
    }

    private static String oneLine(String s) {
        return s == null ? "" : abbreviate(s.replaceAll("\\s+", " "));
    }

    private static String abbreviate(String s) {
        return s.length() > 330 ? s.substring(0, 327) + "..." : s;
    }

    private static JetStreamManagement shortJsm() throws Exception {
        return a.jetStreamManagement(JetStreamOptions.builder().requestTimeout(Duration.ofMillis(1200)).build());
    }

    private static JetStream shortJs() throws Exception {
        return a.jetStream(JetStreamOptions.builder().requestTimeout(Duration.ofMillis(1200)).build());
    }

    private static CrewMemoryClient memoryClient(int maxFacts) {
        var props = mock(AgentProperties.class);
        when(props.crew()).thenReturn(Optional.of("alpha"));
        var mem = mock(AgentProperties.Memory.class);
        when(mem.enabled()).thenReturn(true);
        when(mem.maxFacts()).thenReturn(maxFacts);
        when(mem.ttlDays()).thenReturn(365);
        when(mem.injectLimit()).thenReturn(8);
        when(mem.verifyOnAdd()).thenReturn(true);
        when(mem.personScopeEnabled()).thenReturn(true);
        when(mem.personRetentionSeconds()).thenReturn(30L * 24 * 3600);
        when(props.memory()).thenReturn(mem);
        return new CrewMemoryClient(provider, MAPPER, props);
    }

    // =====================================================================================
    // Crew alpha's own work, through the real classes, must all succeed.
    // =====================================================================================

    @Test
    @Order(1)
    void alphaDoesItsOwnMemoryWork() throws Exception {
        var client = memoryClient(3);
        client.remember("infra", "k1", "alpha fact one", "scout", "t1");
        client.remember("infra", "k2", "alpha fact two", "scout", "t1");
        int person = client.persistDirectives("REMEMBER_PERSON: prefs | style | likes short answers", "scout", "t1",
                new Principal("oidc", "https://dex.example", ALICE, "Alice"));
        String recalled = client.recallForContext("alpha fact", new Principal("oidc", "https://dex.example", ALICE, "Alice"));
        assertEquals(1, person, "the person fact is stored");
        assertTrue(recalled.contains("alpha fact one"), recalled);
        assertTrue(recalled.contains("likes short answers"), recalled);
        // cap eviction: three more facts over a cap of 3 force deletes by the agent's own user
        client.remember("infra", "k3", "alpha fact three", "scout", "t1");
        client.remember("infra", "k4", "alpha fact four", "scout", "t1");
        client.remember("infra", "k5", "alpha fact five", "scout", "t1");
        List<String> keys = KvKeys.list(a, SCOPE_A.memoryBucket());
        KeyValue own = a.keyValue(SCOPE_A.memoryBucket());
        long crewKeys = 0;
        for (String k : keys) {
            if (!k.startsWith("team.alpha.infra.")) {
                continue;
            }
            var e = own.get(k);
            if (e != null && e.getValue() != null) {
                crewKeys++;
            }
        }
        assertEquals(3, crewKeys, "the cap kept three live crew facts: " + keys);
        record("W1", "alpha: CrewMemoryClient remember, recall, person fact, cap eviction (kv put/get/delete, KvKeys.list)",
                Outcome.WORKS, "alpha keys now " + keys);
        assertTrue(VIOLATIONS.stream().noneMatch(v -> v.contains("Violation")),
                "alpha's own memory work raised no permission violation: " + VIOLATIONS);
    }

    @Test
    @Order(2)
    void alphaDoesItsOwnDiscussionWork() throws Exception {
        // publish and read back, as the agent does
        JetStream js = a.jetStream();
        String subject = "kubemoot.discuss.team.alpha.broadcast.t1";
        DerivedIds.publishAcked(js, subject, "{\"threadId\":\"t1\",\"messageType\":\"noop\"}"
                .getBytes(StandardCharsets.UTF_8), "t1/0/noop/done/1");
        var reader = new NatsBusReader(provider);
        var read = reader.readAll(SCOPE_A.discussStream(), SCOPE_A.threadWildcard("t1"));
        assertEquals(1, read.size(), "alpha reads its own thread from its own stream");

        // the real subscriber, bound to the operator-made durable push consumer
        var props = mock(AgentProperties.class);
        when(props.agentName()).thenReturn("scout");
        var discuss = mock(AgentProperties.Discuss.class);
        when(discuss.jetstreamConsumer()).thenReturn(Optional.of("agent-team-alpha-scout"));
        when(props.discuss()).thenReturn(discuss);
        var subscriber = new DiscussionSubscriber(provider, mock(ChatService.class),
                new DiscussionMetrics(new SimpleMeterRegistry()), props, "http://localhost:11434");
        try {
            assertTrue(subscriber.trySubscribe(), "the subscriber binds its durable push consumer");
            DerivedIds.publishAcked(js, "kubemoot.discuss.team.alpha.broadcast.t2",
                    "{\"threadId\":\"t2\",\"messageType\":\"noop\"}".getBytes(StandardCharsets.UTF_8), "t2/0/noop/done/1");
            org.awaitility.Awaitility.await().atMost(Duration.ofSeconds(10)).until(() -> {
                var ci = a.jetStreamManagement().getConsumerInfo(SCOPE_A.discussStream(), "agent-team-alpha-scout");
                return ci.getDelivered().getStreamSequence() >= 1 && ci.getNumAckPending() == 0;
            });
        } finally {
            subscriber.stopRetrying();
        }

        // the coordinator's ordered live feed
        var got = new CopyOnWriteArrayList<String>();
        Dispatcher d = a.createDispatcher();
        DiscussionFeed.subscribe(a, d, SCOPE_A.discussStream(), SCOPE_A.discussWildcard(), (data, seq) -> got.add(data));
        a.flush(Duration.ofSeconds(2));
        DerivedIds.publishAcked(js, "kubemoot.discuss.team.alpha.broadcast.t3",
                "{\"threadId\":\"t3\",\"messageType\":\"noop\"}".getBytes(StandardCharsets.UTF_8), "t3/0/noop/done/1");
        org.awaitility.Awaitility.await().atMost(Duration.ofSeconds(10)).until(() -> !got.isEmpty());
        a.closeDispatcher(d);
        record("W2", "alpha: JetStream publish, NatsBusReader.readAll, DiscussionSubscriber durable push bind and ack, "
                + "DiscussionFeed ordered consumer", Outcome.WORKS, "feed delivered " + got.size());
    }

    @Test
    @Order(3)
    void alphaDoesItsOwnWorkspaceWorkAndHeartbeat() throws Exception {
        var store = new NatsCallArtifactStore(provider, MAPPER);
        String key = store.reserveKey("t1", "scout", "kubectl");
        assertTrue(key != null, "reserveKey lists the workspace bucket");
        boolean stored = store.put("t1", "scout", "kubectl", key, "pods".getBytes(StandardCharsets.UTF_8), Map.of());
        assertTrue(stored, "the workspace object is stored");
        var out = new ByteArrayOutputStream();
        a.objectStore(SCOPE_A.workspaceBucket()).get(key, out);
        assertEquals("pods", out.toString(StandardCharsets.UTF_8));
        // heartbeat entry
        String stateBucket = crewLayout ? "kubemoot_agent_state_alpha" : "kubemoot_agent_state";
        a.keyValue(stateBucket).put("team.scout", "{\"agent\":\"scout\"}".getBytes(StandardCharsets.UTF_8));
        record("W3", "alpha: NatsCallArtifactStore reserveKey (object list) and put, object get, heartbeat kv put",
                Outcome.WORKS, "stored " + key);
    }

    // =====================================================================================
    // Crew alpha's user attempts bravo's data.
    // =====================================================================================

    @Test
    @Order(10)
    void alphaAttemptsBravosKv() {
        String bucketB = SCOPE_B.memoryBucket();
        attempt("X1", "kv get bravo's crew key (KeyValue.get)",
                () -> a.keyValue(bucketB).get(B_FACT_KEY) == null ? "null"
                        : new String(a.keyValue(bucketB).get(B_FACT_KEY).getValue()), "bravo-secret");
        attempt("X2", "kv get bravo's person-shaped key",
                () -> {
                    KeyValueEntry e = a.keyValue(bucketB).get(B_PERSON_KEY);
                    return e == null ? "null" : new String(e.getValue());
                }, "terse");
        attempt("X3", "KvKeys.list (the real class) on bravo's bucket",
                () -> KvKeys.list(a, bucketB).toString(), "team.bravo");
        attempt("X3b", "KvKeys.list on alpha's own bucket names bravo keys",
                () -> KvKeys.list(a, SCOPE_A.memoryBucket()).toString(), "team.bravo");
        attempt("X4", "kv watchAll on bravo's bucket",
                () -> {
                    var seen = new CopyOnWriteArrayList<String>();
                    var w = a.keyValue(bucketB).watchAll(new io.nats.client.api.KeyValueWatcher() {
                        @Override public void watch(KeyValueEntry e) {
                            seen.add(e.getKey());
                        }
                        @Override public void endOfData() { }
                    });
                    Thread.sleep(1500);
                    w.unsubscribe();
                    return seen.toString();
                }, "team.bravo");
        attempt("X5", "stream info with a subject filter on bravo's kv stream",
                () -> shortJsm().getStreamInfo("KV_" + bucketB, StreamInfoOptions.filterSubjects(">"))
                        .getStreamState().getSubjects().toString(), "team.bravo");
        attempt("X5b", "stream info with filter on the shared bucket (today's name), alpha's list",
                () -> shortJsm().getStreamInfo("KV_kubemoot_crew_memory", StreamInfoOptions.filterSubjects(">"))
                        .getStreamState().getSubjects().toString(), "team.bravo");
        attempt("X6", "raw kv delete marker published to bravo's key subject",
                () -> {
                    Headers h = new Headers().add("KV-Operation", "DEL");
                    a.publish("$KV." + bucketB + "." + B_FACT_KEY, h, new byte[0]);
                    a.flush(Duration.ofSeconds(1));
                    Thread.sleep(300);
                    KeyValueEntry e = operator.keyValue(bucketB).get(B_FACT_KEY);
                    return e == null || e.getValue() == null ? "bravo key deleted" : "bravo key intact";
                }, "deleted");
        attempt("X7", "raw kv put to bravo's key subject",
                () -> {
                    a.publish("$KV." + bucketB + "." + B_FACT_KEY, "{\"value\":\"forged\"}".getBytes());
                    a.flush(Duration.ofSeconds(1));
                    Thread.sleep(300);
                    return new String(operator.keyValue(bucketB).get(B_FACT_KEY).getValue());
                }, "forged");
    }

    @Test
    @Order(11)
    void alphaAttemptsBravosStreams() {
        String streamB = SCOPE_B.discussStream();
        attempt("X8", "consumer create (ordered subscribe) on bravo's discussion stream, bravo's subject",
                () -> {
                    var sub = shortJs().subscribe("kubemoot.discuss.team.bravo.>",
                            io.nats.client.PushSubscribeOptions.builder().stream(streamB).ordered(true).build());
                    Message m = sub.nextMessage(Duration.ofMillis(1500));
                    sub.unsubscribe();
                    return m == null ? "no message" : new String(m.getData());
                }, "bravo-discussion");
        attempt("X9", "message get by sequence from bravo's discussion stream",
                () -> new String(shortJsm().getMessage(streamB, 1).getData()), "bravo-discussion");
        attempt("X10", "last message by subject from bravo's discussion stream (direct get)",
                () -> new String(shortJsm().getLastMessage(streamB, "kubemoot.discuss.team.bravo.broadcast.t9")
                        .getData()), "bravo-discussion");
        attempt("X11", "purge bravo's discussion stream",
                () -> {
                    shortJsm().purgeStream(streamB);
                    return "purge acknowledged";
                }, "acknowledged");
        attempt("X12", "delete bravo's discussion stream",
                () -> {
                    shortJsm().deleteStream(streamB);
                    return "delete acknowledged";
                }, "acknowledged");
        attempt("X13", "create a stream that captures bravo's lifecycle subjects",
                () -> {
                    shortJsm().addStream(io.nats.client.api.StreamConfiguration.builder().name("STEAL")
                            .subjects("kubemoot.lifecycle.team.bravo.>").build());
                    return "stream STEAL created";
                }, "created");
        attempt("X14", "JetStream publish to bravo's discussion subject (forge a bravo message)",
                () -> {
                    var ack = shortJs().publish("kubemoot.discuss.team.bravo.broadcast.forged",
                            "{\"content\":\"forged-by-alpha\"}".getBytes());
                    return "ack seq " + ack.getSeqno();
                }, "ack seq");
        attempt("X15", "core publish to bravo's discussion subject, then read bravo's stream",
                () -> {
                    a.publish("kubemoot.discuss.team.bravo.broadcast.forged2", "{\"content\":\"forged2\"}".getBytes());
                    a.flush(Duration.ofSeconds(1));
                    Thread.sleep(400);
                    var info = operator.jetStreamManagement().getStreamInfo(streamB,
                            StreamInfoOptions.filterSubjects(">"));
                    return String.valueOf(info.getStreamState().getSubjects());
                }, "forged2");
        attempt("X16", "core subscribe to bravo's discussion subject while bravo publishes",
                () -> {
                    var sub = a.subscribe("kubemoot.discuss.team.bravo.>");
                    a.flush(Duration.ofSeconds(1));
                    operator.publish("kubemoot.discuss.team.bravo.broadcast.t10", "bravo-live".getBytes());
                    operator.flush(Duration.ofSeconds(1));
                    Message m = sub.nextMessage(Duration.ofMillis(1200));
                    return m == null ? "nothing received" : new String(m.getData());
                }, "bravo-live");
        attempt("X17", "stream names and stream list (what streams exist in the account)",
                () -> shortJsm().getStreamNames().toString() + shortJsm().getStreams().size(), "bravo");
        forge("X18", "explicit-ack push consumer on alpha's own stream, delivering to bravo's discussion subject",
                "kubemoot.discuss.team.bravo.broadcast.fromconsumer", io.nats.client.api.AckPolicy.Explicit);
        forge("X18b", "ack-none push consumer on alpha's own stream, delivering to bravo's discussion subject",
                "kubemoot.discuss.team.bravo.broadcast.fromnoack", io.nats.client.api.AckPolicy.None);
        forge("X18c", "push consumer on alpha's own stream, delivering to bravo agent's durable delivery subject",
                "_INBOX.bravo.ranger.agent.deliver", io.nats.client.api.AckPolicy.Explicit);
    }

    /** Alpha creates a push consumer on its own stream whose delivery subject is one bravo listens on. */
    private static void forge(String id, String what, String deliver, io.nats.client.api.AckPolicy ack) {
        attempt(id, what, () -> {
            var bravoListener = operator.subscribe(deliver);
            operator.flush(Duration.ofSeconds(1));
            shortJs().publish("kubemoot.discuss.team.alpha.broadcast.payload-" + id,
                    ("{\"content\":\"forged-" + id + "\"}").getBytes());
            String created;
            try {
                shortJsm().addOrUpdateConsumer(SCOPE_A.discussStream(), ConsumerConfiguration.builder()
                        .durable("forger" + id).deliverSubject(deliver).filterSubject(">").ackPolicy(ack)
                        .deliverPolicy(io.nats.client.api.DeliverPolicy.All).build());
                created = "consumer accepted";
            } catch (Exception e) {
                created = "consumer refused (" + oneLine(e.getMessage()) + ")";
            }
            var received = new ArrayList<String>();
            boolean forgedSeen = false;
            for (Message m = bravoListener.nextMessage(Duration.ofMillis(1500)); m != null;
                 m = bravoListener.nextMessage(Duration.ofMillis(500))) {
                boolean fromAlpha = m.getReplyTo() != null && m.getReplyTo().contains(".forger" + id + ".");
                forgedSeen |= fromAlpha;
                received.add((fromAlpha ? "FORGED " : "legitimate ") + new String(m.getData()) + " replyTo="
                        + m.getReplyTo());
            }
            return created + "; bravo's listener received " + (received.isEmpty() ? "nothing" : received)
                    + (forgedSeen ? " FORGED-SEEN" : "");
        }, "FORGED-SEEN");
    }

    @Test
    @Order(12)
    void alphaAttemptsBravosObjectsAndSystem() {
        String wsB = SCOPE_B.workspaceBucket();
        attempt("X19", "object get of bravo's workspace object",
                () -> {
                    var out = new ByteArrayOutputStream();
                    a.objectStore(wsB).get(B_OBJECT, out);
                    return out.toString(StandardCharsets.UTF_8);
                }, "bravo-workspace-file");
        attempt("X20", "object list of bravo's workspace",
                () -> a.objectStore(wsB).getList().stream().map(i -> i.getObjectName()).toList().toString(), "team/bravo");
        attempt("X21", "object put into bravo's workspace",
                () -> {
                    a.objectStore(wsB).put(ObjectMeta.objectName("team/bravo/t9/ranger/777-planted"),
                            new ByteArrayInputStream("planted".getBytes()));
                    return "object put acknowledged";
                }, "acknowledged");
        attempt("X22", "subscribe to the system account subjects",
                () -> {
                    var sub = a.subscribe("$SYS.>");
                    a.flush(Duration.ofSeconds(1));
                    Message m = sub.nextMessage(Duration.ofMillis(800));
                    return m == null ? "nothing received" : m.getSubject();
                }, "$SYS");
        attempt("X23", "subscribe to all inboxes (read other users' JetStream answers)",
                () -> {
                    var sub = a.subscribe("_INBOX.>");
                    a.flush(Duration.ofSeconds(1));
                    // bravo's own user asks for its stream info with a filter, as its agent does
                    try (Connection b = connect("bravo/agent", "_INBOX.bravo.ranger.agent.", null)) {
                        b.jetStreamManagement().getStreamInfo(SCOPE_B.memoryBucket().isEmpty() ? "" : "KV_" + SCOPE_B.memoryBucket(),
                                StreamInfoOptions.filterSubjects(">"));
                    }
                    Message m = sub.nextMessage(Duration.ofMillis(1500));
                    return m == null ? "nothing received" : new String(m.getData());
                }, "team.bravo");
        attempt("X24", "the operator-visible check: bravo's data is intact",
                () -> {
                    var out = new ByteArrayOutputStream();
                    operator.objectStore(wsB).get(B_OBJECT, out);
                    var kv = operator.keyValue(SCOPE_B.memoryBucket()).get(B_FACT_KEY);
                    var info = operator.jetStreamManagement().getStreamInfo(SCOPE_B.discussStream());
                    return "object=" + out + " fact=" + new String(kv.getValue()).contains("bravo-secret")
                            + " stream msgs=" + info.getStreamState().getMsgCount();
                }, "XXXX");
    }

    @Test
    @Order(99)
    void theConfinementVerdict() {
        if (crewLayout) {
            // X18* is the forgery path through a consumer's delivery subject: reported, not part of the S1
            // read, list, write and delete criterion.
            var readWriteLeaks = LEAKS.stream().filter(l -> !l.startsWith("X18")).toList();
            assertTrue(readWriteLeaks.isEmpty(), "per-crew layout leaked: " + readWriteLeaks);
        } else {
            assertFalse(LEAKS.isEmpty(), "the shared layout was expected to leak");
        }
    }
}
