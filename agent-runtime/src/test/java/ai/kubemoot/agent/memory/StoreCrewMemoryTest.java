package ai.kubemoot.agent.memory;

import ai.kubemoot.agent.config.AgentProperties;
import ai.kubemoot.agent.requester.Principal;
import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import com.sun.net.httpserver.HttpServer;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;

import java.io.IOException;
import java.net.InetSocketAddress;
import java.net.URI;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.time.Duration;
import java.util.List;
import java.util.Map;
import java.util.Optional;
import java.util.concurrent.ConcurrentHashMap;
import java.util.concurrent.CopyOnWriteArrayList;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.when;

/**
 * StoreCrewMemory against a stand-in for the store's HTTP API: how a turn maps onto requests, what
 * is never sent, and that an unreachable or refusing store never fails a turn. The same class runs
 * against the real store in MootStoreMemoryIT.
 */
class StoreCrewMemoryTest {

    private static final String TOKEN = "projected-token-value-9f3a";
    private static final String ALICE = "a1".repeat(32);
    private static final String ALICE_NAME = "Alice Example";

    private static final String ASSERTION = "eyJhbGciOiJFUzI1NiJ9.eyJzdWIiOiJhbGljZSJ9.c2lnbmF0dXJl";

    private record Seen(String method, String path, String auth, String body, String assertion) {
    }

    private final ObjectMapper mapper = new ObjectMapper();
    private final List<Seen> seen = new CopyOnWriteArrayList<>();
    private final Map<String, String> answers = new ConcurrentHashMap<>();
    private final Map<String, Integer> statuses = new ConcurrentHashMap<>();
    private HttpServer server;
    private Path tokenFile;

    @BeforeEach
    void start(@TempDir Path dir) throws Exception {
        tokenFile = dir.resolve("token");
        Files.writeString(tokenFile, TOKEN + "\n");
        server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        server.createContext("/", exchange -> {
            String body = new String(exchange.getRequestBody().readAllBytes(), StandardCharsets.UTF_8);
            String path = exchange.getRequestURI().getPath();
            seen.add(new Seen(exchange.getRequestMethod(), path, exchange.getRequestHeaders().getFirst("Authorization"), body,
                    exchange.getRequestHeaders().getFirst(MootStoreClient.PERSON_ASSERTION_HEADER)));
            byte[] out = answers.getOrDefault(path, "{}").getBytes(StandardCharsets.UTF_8);
            exchange.sendResponseHeaders(statuses.getOrDefault(path, 200), out.length);
            exchange.getResponseBody().write(out);
            exchange.close();
        });
        server.start();
        answers.put("/v1/capabilities", "{\"semanticRecall\":false,\"vectorDim\":768,\"people\":true}");
        answers.put("/v1/memory/write", "{\"status\":\"accepted\"}");
    }

    @AfterEach
    void stop() {
        server.stop(0);
    }

    private StoreCrewMemory memory(String crew, boolean personScope) {
        var props = mock(AgentProperties.class);
        when(props.crew()).thenReturn(Optional.ofNullable(crew));
        var mem = mock(AgentProperties.Memory.class);
        when(mem.enabled()).thenReturn(true);
        when(mem.injectLimit()).thenReturn(8);
        when(mem.personScopeEnabled()).thenReturn(personScope);
        when(props.memory()).thenReturn(mem);
        var client = new MootStoreClient(URI.create("http://127.0.0.1:" + server.getAddress().getPort() + "/"), tokenFile,
                Duration.ofSeconds(2), mapper);
        return new StoreCrewMemory(client, mapper, props);
    }

    private static Principal alice() {
        return new Principal("oidc", "https://dex.example", ALICE, ALICE_NAME, ASSERTION);
    }

    private static Principal aliceWithoutAssertion() {
        return new Principal("oidc", "https://dex.example", ALICE, ALICE_NAME);
    }

    private JsonNode lastWrite() throws IOException {
        for (int i = seen.size() - 1; i >= 0; i--) {
            if (seen.get(i).path().equals("/v1/memory/write")) {
                return mapper.readTree(seen.get(i).body());
            }
        }
        throw new AssertionError("no write was sent");
    }

    @Test
    void recallFormatsTheCrewsFactsAndAsksTheStoreForExactlyTheCrewsScope() throws Exception {
        answers.put("/v1/memory/recall", "{\"hits\":[{\"fact\":{\"id\":\"gpu/rig0\",\"text\":\"RTX 5090, 32 GB\","
                + "\"attributes\":{\"topic\":\"gpu\",\"key\":\"rig0\"}},\"relevant\":true}]}");
        String out = memory("alpha", false).recallForContext("what GPU is on rig0?", null);
        assertTrue(out.startsWith("## Crew Working Memory\n"), out);
        assertTrue(out.contains("- [gpu] rig0 = RTX 5090, 32 GB\n"), out);
        assertTrue(out.endsWith("This crew does not keep facts about people.\n"), out);
        Seen call = seen.get(0);
        assertEquals("Bearer " + TOKEN, call.auth());
        JsonNode body = mapper.readTree(call.body());
        assertEquals("crew", body.path("scope").path("scope").asText());
        assertEquals("alpha", body.path("scope").path("ref").asText());
        assertEquals(8, body.path("query").path("k").asInt());
        assertFalse(call.body().contains(TOKEN), "the token authenticates the pod; it is never in a body");
    }

    @Test
    void recallWithNothingKnownIsEmptyUnlessPeopleAreKept() {
        answers.put("/v1/memory/recall", "{\"hits\":[]}");
        assertEquals("", memory("alpha", false).recallForContext("q", null));
        String withNote = memory("alpha", true).recallForContext("q", null);
        assertTrue(withNote.contains("no verified person"), withNote);
    }

    @Test
    void aPersonsFactsComeFromTheirOwnScopeOnlyWhenTheCrewKeepsThem() throws Exception {
        answers.put("/v1/memory/recall", "{\"hits\":[{\"fact\":{\"id\":\"style/tone\",\"text\":\"terse\","
                + "\"attributes\":{\"topic\":\"style\",\"key\":\"tone\"}}}]}");
        String out = memory("alpha", true).recallForContext("q", alice());
        assertTrue(out.contains("## Facts About The Person Asking"), out);
        List<String> scopes = seen.stream().map(s -> s.body()).toList();
        assertEquals(2, scopes.size(), "one recall for the crew, one for the person");
        JsonNode person = mapper.readTree(scopes.get(1));
        assertEquals("person", person.path("scope").path("scope").asText());
        assertEquals(ALICE, person.path("scope").path("ref").asText());
        seen.clear();
        memory("alpha", false).recallForContext("q", alice());
        assertEquals(1, seen.size(), "a crew that keeps no facts about people never asks for a person's");
        seen.clear();
        memory("alpha", true).recallForContext("q", new Principal(Principal.KIND_ANONYMOUS, null, null, null));
        assertEquals(1, seen.size(), "an anonymous turn gets crew scope only");
    }

    @Test
    void theDoorsAssertionTravelsWithEveryRequestThatNamesThePersonAndOnlyThose() throws Exception {
        var memory = memory("alpha", true);
        memory.recallForContext("q", alice());
        memory.persistDirectives("REMEMBER: a | b | c\nREMEMBER_PERSON: d | e | f", "agent", "thread-1", alice());
        for (Seen s : seen) {
            boolean namesPerson = s.body().contains("\"person\"") || s.body().contains("\"principal\"");
            if (s.path().startsWith("/v1/memory/")) {
                assertEquals(namesPerson ? ASSERTION : null, s.assertion(), s.path() + " " + s.body());
            } else {
                assertEquals(null, s.assertion(), "capabilities need none");
            }
            assertFalse(s.body().contains(ASSERTION), "the assertion is a header, never a body");
        }
        assertEquals(1, seen.stream().filter(s -> s.assertion() != null && s.path().endsWith("/recall")).count());
        assertEquals(2, seen.stream().filter(s -> s.assertion() != null && s.path().endsWith("/write")).count());
    }

    @Test
    void aTurnWithNoAssertionHasNoPersonScopeAndLinksNoFactToAPerson() throws Exception {
        var memory = memory("alpha", true);
        memory.recallForContext("q", aliceWithoutAssertion());
        assertEquals(1, seen.size(), "only the crew's recall: the store would refuse a person's");
        seen.clear();
        assertEquals(1, memory.persistDirectives("REMEMBER: a | b | c\nREMEMBER_PERSON: d | e | f", "agent", "t",
                aliceWithoutAssertion()));
        assertFalse(lastWrite().path("fact").path("source").has("principal"));
        assertTrue(seen.stream().noneMatch(s -> s.assertion() != null));
        assertTrue(seen.stream().noneMatch(s -> s.body().contains("\"person\"")), "no person-scope request was made");
    }

    @Test
    void aRefusingOrUnavailableStoreMeansNoRecallAndNoFailure() {
        for (int status : new int[] {401, 403, 404, 500, 503}) {
            statuses.put("/v1/memory/recall", status);
            assertEquals("", memory("alpha", false).recallForContext("q", null), "status " + status);
        }
    }

    @Test
    void anUnreachableStoreDoesNotFailATurn() {
        var memory = memory("alpha", true);
        server.stop(0);
        assertEquals("", memory.recallForContext("q", alice()));
        assertEquals(0, memory.persistDirectives("REMEMBER: a | b | c", "agent", "thread-1", alice()));
    }

    @Test
    void aMissingTokenFileMeansNoMemoryNotAFailure() throws Exception {
        Files.delete(tokenFile);
        assertEquals("", memory("alpha", false).recallForContext("q", null));
        assertEquals(0, memory("alpha", false).persistDirectives("REMEMBER: a | b | c", "agent", null, null));
    }

    @Test
    void aCrewFactIsWrittenToTheCrewScopeWithItsTopicKeyAndProvenance() throws Exception {
        int n = memory("alpha", false).persistDirectives("REMEMBER: gpu-topology | rig0 | exported_namespace=ollama-rig0",
                "obs-metrics", "thread-7", null);
        assertEquals(1, n);
        JsonNode body = lastWrite();
        assertEquals("crew", body.path("scope").path("scope").asText());
        assertEquals("alpha", body.path("scope").path("ref").asText());
        JsonNode fact = body.path("fact");
        assertEquals("gpu-topology/rig0", fact.path("id").asText());
        assertEquals("exported_namespace=ollama-rig0", fact.path("text").asText());
        assertEquals("gpu-topology", fact.path("attributes").path("topic").asText());
        assertEquals("rig0", fact.path("attributes").path("key").asText());
        assertEquals("obs-metrics", fact.path("attributes").path("learnedBy").asText());
        assertEquals("thread-7", fact.path("source").path("conversationId").asText());
        assertFalse(fact.path("source").has("principal"), "an anonymous turn names no person");
    }

    @Test
    void aVerifiedPersonIsLinkedToTheFactOnlyWhenTheStoreKeepsPeopleData() throws Exception {
        memory("alpha", false).persistDirectives("REMEMBER: a | b | c", "agent", "thread-1", alice());
        assertEquals(ALICE, lastWrite().path("fact").path("source").path("principal").asText());
        seen.clear();
        answers.put("/v1/capabilities", "{\"semanticRecall\":false,\"vectorDim\":768,\"people\":false}");
        memory("alpha", false).persistDirectives("REMEMBER: a | b | c", "agent", "thread-1", alice());
        assertFalse(lastWrite().path("fact").path("source").has("principal"),
                "the store refuses an identified source when it keeps no people data, so none is sent");
    }

    @Test
    void aPersonFactGoesToTheirScopeAndOnlyForAVerifiedPersonOfACrewThatKeepsThem() throws Exception {
        assertEquals(1, memory("alpha", true).persistDirectives("REMEMBER_PERSON: style | tone | terse", "agent", "t", alice()));
        JsonNode body = lastWrite();
        assertEquals("person", body.path("scope").path("scope").asText());
        assertEquals(ALICE, body.path("scope").path("ref").asText());
        seen.clear();
        assertEquals(0, memory("alpha", false).persistDirectives("REMEMBER_PERSON: a | b | c", "agent", "t", alice()));
        assertEquals(0, memory("alpha", true).persistDirectives("REMEMBER_PERSON: a | b | c", "agent", "t",
                new Principal(Principal.KIND_ANONYMOUS, null, null, null)));
        assertEquals(0, memory("alpha", true).persistDirectives("REMEMBER_PERSON: a | b | c", "agent", "t", null));
        assertTrue(seen.stream().noneMatch(s -> s.path().equals("/v1/memory/write")), "nothing about a person was sent");
    }

    @Test
    void aPersonsNameAndTheTokenAreNeverSent() {
        var memory = memory("alpha", true);
        memory.recallForContext("who am I?", alice());
        memory.persistDirectives("REMEMBER: a | b | c\nREMEMBER_PERSON: d | e | f", "agent", "thread-1", alice());
        assertFalse(seen.isEmpty());
        for (Seen s : seen) {
            assertFalse(s.body().contains(ALICE_NAME), "the display name stays at the door: " + s.body());
            assertFalse(s.body().contains(TOKEN), s.body());
            assertFalse(s.path().contains(ALICE), "a principal never rides in a path");
        }
    }

    @Test
    void aRefusedWriteIsNotCountedAsKept() {
        answers.put("/v1/memory/write", "{\"status\":\"rejected\",\"reason\":\"the fact looks like a credential\"}");
        assertEquals(0, memory("alpha", false).persistDirectives("REMEMBER: a | b | c", "agent", "t", null));
    }

    @Test
    void capabilitiesAreAskedOnceForSeveralTurns() {
        var memory = memory("alpha", false);
        memory.persistDirectives("REMEMBER: a | b | c", "agent", "t", alice());
        memory.persistDirectives("REMEMBER: d | e | f", "agent", "t", alice());
        assertEquals(1, seen.stream().filter(s -> s.path().equals("/v1/capabilities")).count());
    }

    @Test
    void aCrewlessAgentOrDisabledMemoryTalksToNoOne() {
        assertEquals("", memory(null, true).recallForContext("q", alice()));
        assertEquals(0, memory(null, true).persistDirectives("REMEMBER: a | b | c", "agent", "t", alice()));
        assertEquals(0, memory("alpha", false).persistDirectives("no directive here", "agent", "t", null));
        assertEquals(0, memory("alpha", false).persistDirectives(null, "agent", "t", null));
        assertTrue(seen.isEmpty());
    }

    @Test
    void theStoreUrlMayCarryAPathPrefix() throws Exception {
        answers.put("/prefix/v1/memory/recall", "{\"hits\":[]}");
        var props = mock(AgentProperties.class);
        when(props.crew()).thenReturn(Optional.of("alpha"));
        var mem = mock(AgentProperties.Memory.class);
        when(mem.enabled()).thenReturn(true);
        when(mem.injectLimit()).thenReturn(8);
        when(props.memory()).thenReturn(mem);
        var client = new MootStoreClient(URI.create("http://127.0.0.1:" + server.getAddress().getPort() + "/prefix/"),
                tokenFile, Duration.ofSeconds(2), mapper);
        new StoreCrewMemory(client, mapper, props).recallForContext("q", null);
        assertEquals("/prefix/v1/memory/recall", seen.get(0).path());
    }

    @Test
    void aStoreWithoutAUrlKeepsNoMemoryAndNeverFailsATurn() {
        var props = mock(AgentProperties.class, org.mockito.Mockito.RETURNS_DEEP_STUBS);
        when(props.crew()).thenReturn(Optional.of("alpha"));
        when(props.memory().enabled()).thenReturn(true);
        when(props.memory().injectLimit()).thenReturn(8);
        when(props.memory().store().url()).thenReturn(Optional.empty());
        var memory = new StoreCrewMemory(props, mapper);
        assertEquals("", memory.recallForContext("q", alice()));
        assertEquals(0, memory.persistDirectives("REMEMBER: a | b | c", "agent", "t", alice()));
        assertTrue(seen.isEmpty());
    }

    @Test
    void directivesAreStrippedFromTheUserText() {
        assertEquals("kept", memory("alpha", false).stripDirectives("kept\nREMEMBER: t | k | v"));
    }
}
