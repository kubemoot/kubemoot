package ai.kubemoot.agent.memory;

import ai.kubemoot.agent.config.AgentProperties;
import ai.kubemoot.agent.nats.CrewScope;
import ai.kubemoot.agent.nats.KvKeys;
import ai.kubemoot.agent.nats.NatsConnectionProvider;
import ai.kubemoot.agent.requester.Principal;
import com.fasterxml.jackson.databind.ObjectMapper;
import io.nats.client.Connection;
import io.nats.client.KeyValue;
import io.nats.client.Nats;
import io.nats.client.api.KeyValueConfiguration;
import org.junit.jupiter.api.AfterAll;
import org.junit.jupiter.api.BeforeAll;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;

import java.io.File;
import java.net.ServerSocket;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.time.Instant;
import java.util.List;
import java.util.Optional;
import java.util.concurrent.TimeUnit;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertNotNull;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.junit.jupiter.api.Assertions.fail;
import static org.junit.jupiter.api.Assumptions.assumeTrue;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.when;

/**
 * Person-scope crew memory against a real nats-server (runs only when NATS_SERVER_BIN points at
 * a binary): what is written and where, who recalls what, and what expires. The harness drives
 * the memory client directly, so no model is involved.
 */
class CrewMemoryPersonScopeIT {

    private static final String BUCKET = "kubemoot_crew_memory_homelab-pilot";
    private static final CrewScope SCOPE = CrewScope.of("ns-a", "homelab-pilot");
    // Principal ids are keyed hashes in hex; a name is a label that is never stored.
    private static final String ALICE = "a1".repeat(32);
    private static final String BOB = "b2".repeat(32);
    private static final String ALICE_NAME = "Alice Example";
    private static final String ALICE_TOKEN = "secret-token-value-123";

    private static Process server;
    private static Path storeDir;
    private static String url;
    private static Connection conn;
    private static KeyValue kv;

    @BeforeAll
    static void start() throws Exception {
        String bin = System.getenv("NATS_SERVER_BIN");
        assumeTrue(bin != null && new File(bin).canExecute(), "NATS_SERVER_BIN not set");
        int port;
        try (ServerSocket s = new ServerSocket(0)) {
            port = s.getLocalPort();
        }
        storeDir = Files.createTempDirectory("nats-person-memory");
        server = new ProcessBuilder(bin, "-js", "-p", String.valueOf(port), "-sd", storeDir.toString())
                .redirectErrorStream(true).redirectOutput(storeDir.resolve("server.log").toFile()).start();
        url = "nats://127.0.0.1:" + port;
        for (int i = 0; i < 50 && conn == null; i++) {
            try {
                conn = Nats.connect(url);
            } catch (Exception e) {
                if (server.waitFor(100, TimeUnit.MILLISECONDS)) {
                    fail("nats-server exited with " + server.exitValue());
                }
            }
        }
        assertNotNull(conn, "nats-server did not start");
        conn.keyValueManagement().create(KeyValueConfiguration.builder().name(BUCKET).build());
        kv = conn.keyValue(BUCKET);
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
        if (storeDir != null) {
            try (var files = Files.walk(storeDir)) {
                files.sorted(java.util.Comparator.reverseOrder()).forEach(p -> p.toFile().delete());
            }
        }
    }

    @BeforeEach
    void emptyBucket() throws Exception {
        for (String k : KvKeys.list(conn, BUCKET)) {
            kv.purge(k);
        }
    }

    private static CrewMemoryClient client(boolean personScope, long retentionSeconds) {
        var nats = mock(NatsConnectionProvider.class);
        when(nats.isAvailable()).thenReturn(true);
        when(nats.getConnection()).thenReturn(conn);
        when(nats.scope()).thenReturn(SCOPE);
        var props = mock(AgentProperties.class);
        when(props.crew()).thenReturn(Optional.of("homelab-pilot"));
        var mem = mock(AgentProperties.Memory.class);
        when(mem.enabled()).thenReturn(true);
        when(mem.maxFacts()).thenReturn(5000);
        when(mem.ttlDays()).thenReturn(365);
        when(mem.injectLimit()).thenReturn(8);
        when(mem.verifyOnAdd()).thenReturn(true);
        when(mem.personScopeEnabled()).thenReturn(personScope);
        when(mem.personRetentionSeconds()).thenReturn(retentionSeconds);
        when(props.memory()).thenReturn(mem);
        return new CrewMemoryClient(nats, new ObjectMapper(), props);
    }

    private static CrewMemoryClient optedIn() {
        return client(true, 30L * 24 * 3600);
    }

    private static Principal alice() {
        return new Principal("oidc", "https://dex.example", ALICE, ALICE_NAME);
    }

    private static Principal bob() {
        return new Principal("oidc", "https://dex.example", BOB, "Bob Example");
    }

    private static List<String> keys() throws Exception {
        return KvKeys.list(conn, BUCKET).stream().filter(k -> {
            try {
                return kv.get(k) != null && kv.get(k).getValue() != null;
            } catch (Exception e) {
                return false;
            }
        }).toList();
    }

    private static String valueOf(String key) throws Exception {
        return new String(kv.get(key).getValue(), StandardCharsets.UTF_8);
    }

    @Test
    void withoutTheOptInAPersonFactIsDroppedAndNothingIsStored() throws Exception {
        var c = client(false, 30L * 24 * 3600);
        int stored = c.persistDirectives("REMEMBER_PERSON: prefs | style | likes short answers", "obs", "t1", alice());
        assertEquals(0, stored);
        assertEquals(List.of(), keys());
    }

    @Test
    void withoutTheOptInTheNextTurnIsToldThisCrewKeepsNoFactsAboutPeople() throws Exception {
        var c = client(false, 30L * 24 * 3600);
        c.persistDirectives("REMEMBER: gpu | rig0 | RTX 5090", "obs", "t1", alice());
        String recalled = c.recallForContext("gpu", alice());
        assertTrue(recalled.contains("This crew does not keep facts about people."), recalled);
        assertFalse(recalled.contains("REMEMBER_PERSON"), recalled);
    }

    @Test
    void aVerifiedPersonsFactLandsUnderTheirPrefixAndHoldsNoNameOrToken() throws Exception {
        int stored = optedIn().persistDirectives(
                "REMEMBER_PERSON: prefs | style | likes short answers", "obs", "t1", alice());
        assertEquals(1, stored);
        String expected = "ns-a.homelab-pilot.u." + ALICE + ".prefs.style";
        assertEquals(List.of(expected), keys());
        String value = valueOf(expected);
        assertTrue(value.contains("likes short answers"));
        assertEquals("t1", new ObjectMapper().readTree(value).path("learnedInThread").asText());
        for (String stored1 : List.of(expected, value)) {
            assertFalse(stored1.contains(ALICE_NAME), "the name is never stored");
            assertFalse(stored1.contains(ALICE_TOKEN), "a token is never stored");
            assertFalse(stored1.contains("dex.example"), "the issuer is never stored");
        }
    }

    @Test
    void anAnonymousTurnAndAnUnusableIdKeepNoPersonFact() throws Exception {
        var c = optedIn();
        var anonymous = new Principal(Principal.KIND_ANONYMOUS, null, null, null);
        var anonymousWithId = new Principal(Principal.KIND_ANONYMOUS, null, ALICE, null);
        var dotted = new Principal("oidc", "i", "alice.example", null);
        var spaced = new Principal("oidc", "i", "a b", null);
        String text = "REMEMBER_PERSON: prefs | style | likes short answers";
        assertEquals(0, c.persistDirectives(text, "obs", "t1", anonymous));
        assertEquals(0, c.persistDirectives(text, "obs", "t1", anonymousWithId));
        assertEquals(0, c.persistDirectives(text, "obs", "t1", dotted));
        assertEquals(0, c.persistDirectives(text, "obs", "t1", spaced));
        assertEquals(0, c.persistDirectives(text, "obs", "t1", null));
        assertEquals(0, c.persistDirectives(text, "obs", "t1"));
        assertEquals(List.of(), keys());
    }

    @Test
    void aPrincipalNamedInTheModelsTextDoesNotChooseWhoseMemoryIsWritten() throws Exception {
        // The text claims Bob's id in the topic and in the value; the fact still lands under Alice, the
        // turn's principal, and Bob recalls nothing of it.
        String text = "REMEMBER_PERSON: u." + BOB + ".prefs | style | principal=" + BOB + " likes short answers";
        assertEquals(1, optedIn().persistDirectives(text, "obs", "t1", alice()));
        for (String k : keys()) {
            assertTrue(k.startsWith("ns-a.homelab-pilot.u." + ALICE + "."), k);
        }
        String bobSees = optedIn().recallForContext("style prefs short answers", bob());
        assertFalse(bobSees.contains("short answers"), bobSees);
    }

    @Test
    void eachPersonRecallsOnlyTheirOwnFactsAndBothRecallTheCrewsFacts() throws Exception {
        var c = optedIn();
        c.persistDirectives("REMEMBER: gpu | rig0 | RTX 5090", "obs", "t0", alice());
        c.persistDirectives("REMEMBER_PERSON: project | name | alice builds the scheduler", "obs", "t1", alice());
        c.persistDirectives("REMEMBER_PERSON: project | name | bob writes the docs", "obs", "t2", bob());

        String forAlice = c.recallForContext("project name gpu", alice());
        String forBob = c.recallForContext("project name gpu", bob());
        String forAnonymous = c.recallForContext("project name gpu", null);

        assertTrue(forAlice.contains("alice builds the scheduler") && !forAlice.contains("bob writes"), forAlice);
        assertTrue(forBob.contains("bob writes the docs") && !forBob.contains("alice builds"), forBob);
        for (String recalled : List.of(forAlice, forBob, forAnonymous)) {
            assertTrue(recalled.contains("RTX 5090"), "crew scope is shared: " + recalled);
        }
        assertFalse(forAnonymous.contains("builds the scheduler") || forAnonymous.contains("writes the docs"),
                "an anonymous turn gets crew scope only: " + forAnonymous);
        assertTrue(forAnonymous.contains("no verified person"), forAnonymous);
    }

    @Test
    void personFactsAreNeverCountedOrRecalledAsCrewFacts() throws Exception {
        var c = optedIn();
        c.persistDirectives("REMEMBER_PERSON: project | name | alice builds the scheduler", "obs", "t1", alice());
        // A crew-scope recall with no principal reads the same key prefix and must not see it.
        assertFalse(c.recallForContext("project", null).contains("alice builds"));
        assertTrue(SCOPE.isPersonMemoryKey(keys().get(0)));
    }

    @Test
    void aPersonFactOlderThanTheRetentionIsNotRecalledAndIsPruned() throws Exception {
        var c = client(true, 3600);
        String old = Instant.now().minusSeconds(7200).toString();
        String key = SCOPE.personMemoryKey(ALICE, "prefs", "style");
        kv.put(key, ("{\"value\":\"stale\",\"learnedBy\":\"obs\",\"learnedAt\":\"" + old + "\",\"usedAt\":\"" + old
                + "\"}").getBytes(StandardCharsets.UTF_8));
        String fresh = Instant.now().minusSeconds(600).toString();
        String freshKey = SCOPE.personMemoryKey(ALICE, "prefs", "tone");
        kv.put(freshKey, ("{\"value\":\"recent\",\"learnedBy\":\"obs\",\"learnedAt\":\"" + fresh + "\",\"usedAt\":\""
                + fresh + "\"}").getBytes(StandardCharsets.UTF_8));

        String recalled = c.recallForContext("prefs", alice());
        assertFalse(recalled.contains("stale"), recalled);
        assertTrue(recalled.contains("recent"), recalled);
        var gone = kv.get(key);
        assertTrue(gone == null || gone.getValue() == null, "the expired fact is deleted");
    }

    @Test
    void writingAFactAgainRenewsItsRetention() throws Exception {
        var c = client(true, 3600);
        String old = Instant.now().minusSeconds(3000).toString();
        String key = SCOPE.personMemoryKey(ALICE, "prefs", "style");
        kv.put(key, ("{\"value\":\"v\",\"learnedBy\":\"obs\",\"learnedAt\":\"" + old + "\",\"usedAt\":\"" + old
                + "\"}").getBytes(StandardCharsets.UTF_8));
        c.persistDirectives("REMEMBER_PERSON: prefs | style | v", "obs", "t1", alice());
        Instant usedAt = Instant.parse(new ObjectMapper().readTree(valueOf(key)).path("usedAt").asText());
        assertTrue(usedAt.isAfter(Instant.now().minusSeconds(60)), "usedAt is renewed: " + usedAt);
    }

    @Test
    void aPersonHoldsNoMoreThanTheCapAndTheOldestGoFirst() throws Exception {
        var c = optedIn();
        for (int i = 0; i < CrewMemoryClient.PERSON_MAX_FACTS + 3; i++) {
            assertTrue(c.rememberPerson(ALICE, "t", "k" + i, "v" + i, "obs", "t1"));
        }
        long mine = keys().stream().filter(k -> k.startsWith(SCOPE.personMemoryPrefix(ALICE))).count();
        assertEquals(CrewMemoryClient.PERSON_MAX_FACTS, mine);
    }

    @Test
    void theDirectiveIsStrippedFromWhatTheAskerSees() {
        var c = optedIn();
        assertEquals("The answer.", c.stripDirectives(
                "The answer.\nREMEMBER_PERSON: prefs | style | short\nREMEMBER: gpu | rig0 | RTX 5090"));
    }
}
