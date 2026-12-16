package ai.kubemoot.agent.memory;

import ai.kubemoot.agent.config.AgentProperties;
import ai.kubemoot.agent.requester.Principal;
import com.fasterxml.jackson.databind.ObjectMapper;
import io.nats.client.Connection;
import io.nats.client.JetStreamManagement;
import io.nats.client.KeyValue;
import io.nats.client.Nats;
import org.junit.jupiter.api.AfterAll;
import org.junit.jupiter.api.BeforeAll;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;

import java.io.BufferedReader;
import java.io.File;
import java.io.IOException;
import java.io.InputStreamReader;
import java.net.URI;
import java.net.http.HttpClient;
import java.net.http.HttpRequest;
import java.net.http.HttpResponse;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.time.Duration;
import java.util.Optional;
import java.util.concurrent.TimeUnit;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertNotNull;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.junit.jupiter.api.Assumptions.assumeTrue;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.when;

/**
 * The Java memory client against a running Moot store: the real Go service with an embedded NATS
 * server (cmd/moot-store-dev), started as a process. It runs only when MOOT_STORE_DEV_BIN points at
 * a build of it; CI builds it. It is the second author's test of the store contract: what the
 * runtime asks for and what it is told, through the API, with the store's own authorization.
 */
class MootStoreMemoryIT {

    private static final String ALICE = "a1".repeat(32);
    private static final String BOB = "b2".repeat(32);
    private static final String ALICE_NAME = "Alice Example";
    private static final String TOKEN_ALPHA = "token-agent-alpha";
    private static final String TOKEN_BRAVO = "token-agent-bravo";
    private static final String TOKEN_GATEWAY = "token-gateway";
    private static final String TOKEN_OPERATOR = "token-operator";

    private static final ObjectMapper MAPPER = new ObjectMapper();

    private static Process server;
    private static URI base;
    private static String natsUrl;
    private static Path dir;

    @BeforeAll
    static void start() throws Exception {
        String bin = System.getenv("MOOT_STORE_DEV_BIN");
        assumeTrue(bin != null && new File(bin).canExecute(), "MOOT_STORE_DEV_BIN not set");
        dir = Files.createTempDirectory("moot-store-it");
        server = new ProcessBuilder(bin).redirectError(ProcessBuilder.Redirect.DISCARD).start();
        var out = new BufferedReader(new InputStreamReader(server.getInputStream(), StandardCharsets.UTF_8));
        long deadline = System.nanoTime() + TimeUnit.SECONDS.toNanos(30);
        while ((base == null || natsUrl == null) && System.nanoTime() < deadline) {
            String line = out.readLine();
            if (line == null) {
                break;
            }
            if (line.startsWith("LISTENING ")) {
                base = URI.create(line.substring("LISTENING ".length()).strip() + "/");
            } else if (line.startsWith("NATS ")) {
                natsUrl = line.substring("NATS ".length()).strip();
            }
        }
        assertNotNull(base, "the store did not start");
        assertNotNull(natsUrl);
    }

    @AfterAll
    static void stop() throws Exception {
        if (server != null) {
            server.destroy();
            server.waitFor(5, TimeUnit.SECONDS);
        }
        if (dir != null) {
            try (var files = Files.walk(dir)) {
                files.sorted(java.util.Comparator.reverseOrder()).forEach(p -> p.toFile().delete());
            }
        }
    }

    private static StoreCrewMemory memory(String crew, String token, boolean personScope) throws IOException {
        Path tokenFile = Files.createTempFile(dir, "token", "");
        Files.writeString(tokenFile, token);
        var props = mock(AgentProperties.class);
        when(props.crew()).thenReturn(Optional.of(crew));
        var mem = mock(AgentProperties.Memory.class);
        when(mem.mootRead()).thenReturn(true);
        when(mem.enabled()).thenReturn(true);
        when(mem.injectLimit()).thenReturn(8);
        when(mem.personScopeEnabled()).thenReturn(personScope);
        when(props.memory()).thenReturn(mem);
        var client = new MootStoreClient(base, tokenFile, Duration.ofSeconds(5), MAPPER);
        return new StoreCrewMemory(client, MAPPER, props);
    }

    /** A verified person with the door's assertion, which the development store mints for the test. */
    private static Principal person(String id, String name) throws Exception {
        return person(id, name, "");
    }

    /** As {@link #person(String, String)}, with an assertion that lives only for {@code ttl} (a Go duration). */
    private static Principal person(String id, String name, String ttl) throws Exception {
        String life = ttl.isEmpty() ? "" : "&ttl=" + ttl;
        var req = HttpRequest.newBuilder(base.resolve("/dev/assertion?principal=" + id + "&conversation=conv-it" + life))
                .GET().build();
        HttpResponse<String> resp = HttpClient.newHttpClient().send(req, HttpResponse.BodyHandlers.ofString());
        assertEquals(200, resp.statusCode());
        return new Principal("oidc", "https://dex.example", id, name, resp.body());
    }

    /** The same person as the door left them when it signed no assertion. */
    private static Principal unasserted(Principal p) {
        return new Principal(p.kind(), p.issuer(), p.id(), p.displayName());
    }

    private static int post(String token, String path, String json) throws Exception {
        var req = HttpRequest.newBuilder(base.resolve(path)).header("Authorization", "Bearer " + token)
                .header("Content-Type", "application/json").POST(HttpRequest.BodyPublishers.ofString(json)).build();
        HttpResponse<String> resp = HttpClient.newHttpClient().send(req, HttpResponse.BodyHandlers.ofString());
        return resp.statusCode();
    }

    @Test
    void aCrewFactRoundTripsAndIsRecalledForTheQuestion() throws Exception {
        var alpha = memory("alpha", TOKEN_ALPHA, false);
        assertEquals(1, alpha.persistDirectives("REMEMBER: gpu-topology | rig0 | exported_namespace=ollama-rig0",
                "obs-metrics", "thread-roundtrip", null));
        String out = alpha.recallForContext("which namespace exports rig0?", null);
        assertTrue(out.contains("- [gpu-topology] rig0 = exported_namespace=ollama-rig0"), out);
        assertTrue(out.contains("## Crew Working Memory\n"), out);
    }

    @Test
    void aFactWithNothingRelevantStillFillsFromTheMostRecentlyUsed() throws Exception {
        var alpha = memory("alpha", TOKEN_ALPHA, false);
        alpha.persistDirectives("REMEMBER: backups | schedule | nightly at 02:00", "agent", "thread-recency", null);
        String out = alpha.recallForContext("completely unrelated zebra question", null);
        assertTrue(out.contains("[backups] schedule = nightly at 02:00"), "recall keeps the old behaviour: " + out);
    }

    @Test
    void aCallerCannotReachAnotherCrewsMemory() throws Exception {
        memory("alpha", TOKEN_ALPHA, false).persistDirectives("REMEMBER: secret | alpha-only | alpha value", "a", "t", null);
        // bravo's pod presents bravo's token but claims to be crew alpha: the store decides by the token.
        var impostor = memory("alpha", TOKEN_BRAVO, false);
        assertFalse(impostor.recallForContext("alpha value", null).contains("alpha value"),
                "bravo's token must not read alpha's scope");
        assertEquals(0, impostor.persistDirectives("REMEMBER: planted | k | v", "b", "t", null),
                "bravo's token must not write alpha's scope");
        var bravo = memory("bravo", TOKEN_BRAVO, false);
        assertFalse(bravo.recallForContext("alpha value", null).contains("alpha value"));
        assertTrue(memory("alpha", TOKEN_ALPHA, false).recallForContext("planted", null).contains("alpha value"));
        assertFalse(memory("alpha", TOKEN_ALPHA, false).recallForContext("planted", null).contains("planted"));
    }

    @Test
    void aStrangersTokenGetsNoMemoryAndNoFailure() throws Exception {
        var stranger = memory("alpha", "not-a-token-anyone-issued", true);
        assertEquals("", stranger.recallForContext("q", person(ALICE, ALICE_NAME)));
        assertEquals(0, stranger.persistDirectives("REMEMBER: a | b | c", "agent", "t", person(ALICE, ALICE_NAME)));
    }

    @Test
    void aPersonsFactsAreShownOnlyToThem() throws Exception {
        var alpha = memory("alpha", TOKEN_ALPHA, true);
        assertEquals(1, alpha.persistDirectives("REMEMBER_PERSON: style | tone | terse and direct", "agent", "thread-p",
                person(BOB, "Bob Example")));
        assertTrue(alpha.recallForContext("how should you answer?", person(BOB, "Bob Example")).contains("terse and direct"));
        assertFalse(alpha.recallForContext("how should you answer?", person(ALICE, ALICE_NAME)).contains("terse and direct"));
        assertFalse(alpha.recallForContext("how should you answer?", null).contains("terse and direct"));
    }

    /**
     * The person scope belongs to the door's assertion, not to the runtime's word: a runtime that
     * names a person with no assertion, or with another person's, is refused by the store itself.
     */
    @Test
    void aRuntimeThatNamesAPersonWithoutTheDoorsAssertionIsRefusedByTheStore() throws Exception {
        var alpha = memory("alpha", TOKEN_ALPHA, true);
        assertEquals(1, alpha.persistDirectives("REMEMBER_PERSON: style | tone | likes diagrams", "agent", "t",
                person(BOB, "Bob Example")));
        assertEquals(0, alpha.persistDirectives("REMEMBER_PERSON: style | tone | forged", "agent", "t",
                unasserted(person(BOB, "Bob Example"))), "no assertion, no person scope");
        String scope = "{\"scope\":{\"scope\":\"person\",\"ref\":\"" + BOB + "\"},\"query\":{\"text\":\"x\"}}";
        assertEquals(403, post(TOKEN_ALPHA, "/v1/memory/recall", scope), "the store refuses a bare person request");
        String forged = person(ALICE, ALICE_NAME).assertion();
        assertEquals(403, postWithAssertion(TOKEN_ALPHA, "/v1/memory/recall", scope, forged),
                "alice's assertion opens alice's scope, not bob's");
    }

    private static int postWithAssertion(String token, String path, String json, String assertion) throws Exception {
        var req = HttpRequest.newBuilder(base.resolve(path)).header("Authorization", "Bearer " + token)
                .header(MootStoreClient.PERSON_ASSERTION_HEADER, assertion)
                .header("Content-Type", "application/json").POST(HttpRequest.BodyPublishers.ofString(json)).build();
        return HttpClient.newHttpClient().send(req, HttpResponse.BodyHandlers.ofString()).statusCode();
    }

    /** The three scopes, end to end: bravo's work is promoted to the Moot, and every crew then reads it. */
    @Test
    void theMootsFactsPromotedFromARetiredCrewAreRecalledByAnotherCrewInTheirOwnSection() throws Exception {
        var bravo = memory("bravo", TOKEN_BRAVO, false);
        assertEquals(1, bravo.persistDirectives("REMEMBER: cluster | region | the cluster runs in eu-central-7",
                "agent", "thread-promote", null));
        assertEquals(200, post(TOKEN_OPERATOR, "/v1/memory/promote", "{\"crew\":\"bravo\"}"));

        var alpha = memory("alpha", TOKEN_ALPHA, true);
        alpha.persistDirectives("REMEMBER: gpu | rig9 | rig nine has two accelerators", "agent", "thread-scopes", null);
        alpha.persistDirectives("REMEMBER_PERSON: style | pace | slow and careful", "agent", "thread-scopes",
                person(BOB, "Bob Example"));
        String out = alpha.recallForContext("which region and accelerators and pace?", person(BOB, "Bob Example"));
        int moot = out.indexOf("## Shared Moot Memory");
        int crew = out.indexOf("## Crew Working Memory");
        int person = out.indexOf("## Facts About The Person Asking");
        assertTrue(moot >= 0 && moot < crew && crew < person, out);
        assertTrue(out.contains("eu-central-7") && out.contains("two accelerators") && out.contains("slow and careful"), out);
        String mootWrite = "{\"scope\":{\"scope\":\"moot\"},\"fact\":{\"id\":\"a/b\",\"text\":\"t\"}}";
        assertEquals(403, post(TOKEN_ALPHA, "/v1/memory/write", mootWrite), "no runtime writes the Moot's scope");
    }

    /** The store, not the runtime, decides when the door's assertion has run out. */
    @Test
    void anExpiredAssertionKeepsNothingAndFailsNoTurnWhileALiveOneKeepsWriting() throws Exception {
        var alpha = memory("alpha", TOKEN_ALPHA, true);
        Principal shortLived = person(BOB, "Bob Example", "1s");
        assertEquals(1, alpha.persistDirectives("REMEMBER_PERSON: style | note | written while it lived", "agent", "t",
                shortLived));
        // Until the store stops opening the person scope: past the assertion's expiry and the verifier's clock skew.
        org.awaitility.Awaitility.await().atMost(Duration.ofSeconds(20)).pollInterval(Duration.ofMillis(250))
                .until(() -> !alpha.recallForContext("note", shortLived).contains("## Facts About The Person Asking"));
        assertEquals(0, alpha.persistDirectives("REMEMBER_PERSON: style | note | written after it ended", "agent", "t",
                shortLived), "an expired assertion opens no person scope");
        assertFalse(alpha.recallForContext("note", shortLived).contains("## Facts About The Person Asking"),
                "an expired assertion reads no person scope");
        String fresh = alpha.recallForContext("note", person(BOB, "Bob Example"));
        assertTrue(fresh.contains("written while it lived"), fresh);
        assertFalse(fresh.contains("written after it ended"), fresh);
    }

    @Test
    void aCredentialIsRefusedByTheStoreAndNotCounted() throws Exception {
        var alpha = memory("alpha", TOKEN_ALPHA, false);
        assertEquals(0, alpha.persistDirectives("REMEMBER: deploy | token | ghp_abcdefghijklmnopqrstuvwxyz0123456789", "a", "t", null));
        assertFalse(alpha.recallForContext("deploy token", null).contains("ghp_"));
    }

    /**
     * Erasure by person reaches a crew fact the person produced, and no record the store holds
     * names the person, their display name, or any token.
     */
    @Test
    void erasingAPersonRemovesTheirFactsAndTheStoreHoldsNothingThatNamesThem() throws Exception {
        var alpha = memory("alpha", TOKEN_ALPHA, true);
        assertEquals(1, alpha.persistDirectives("REMEMBER: team | owner | alice runs the staging namespace", "agent",
                "thread-erase", person(ALICE, ALICE_NAME)));
        assertEquals(1, alpha.persistDirectives("REMEMBER_PERSON: style | tone | likes tables", "agent", "thread-erase",
                person(ALICE, ALICE_NAME)));
        assertTrue(alpha.recallForContext("staging namespace owner", person(ALICE, ALICE_NAME)).contains("alice runs the staging"));

        String stored = dumpStore();
        assertTrue(stored.contains("alice runs the staging namespace"), "the dump read the store: " + stored);
        for (String forbidden : new String[] {ALICE, ALICE_NAME, TOKEN_ALPHA, TOKEN_BRAVO, TOKEN_GATEWAY, "dex.example"}) {
            assertFalse(stored.contains(forbidden), "the store holds " + forbidden + ":\n" + stored);
        }

        assertEquals(200, post(TOKEN_GATEWAY, "/v1/erase/principal", "{\"principal\":\"" + ALICE + "\"}"));
        String after = alpha.recallForContext("staging namespace owner", person(ALICE, ALICE_NAME));
        assertFalse(after.contains("alice runs the staging"), after);
        assertFalse(after.contains("likes tables"), after);
    }

    private static String dumpStore() throws Exception {
        var sb = new StringBuilder();
        try (Connection nc = Nats.connect(natsUrl)) {
            for (String bucket : nc.keyValueManagement().getBucketNames()) {
                KeyValue kv = nc.keyValue(bucket);
                for (String key : kv.keys()) {
                    var entry = kv.get(key);
                    sb.append(bucket).append(' ').append(key).append(' ')
                            .append(entry == null ? "" : new String(entry.getValue(), StandardCharsets.UTF_8)).append('\n');
                }
            }
            JetStreamManagement jsm = nc.jetStreamManagement();
            for (String stream : jsm.getStreamNames()) {
                if (stream.startsWith("KV_")) {
                    continue;
                }
                var state = jsm.getStreamInfo(stream).getStreamState();
                for (long seq = state.getFirstSequence(); state.getMsgCount() > 0 && seq <= state.getLastSequence(); seq++) {
                    var info = jsm.getMessage(stream, seq);
                    sb.append(stream).append(' ').append(info.getSubject()).append(' ')
                            .append(new String(info.getData(), StandardCharsets.UTF_8)).append('\n');
                }
            }
        }
        return sb.toString();
    }
}
