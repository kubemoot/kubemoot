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
        return memory(crew, personScope, true);
    }

    private StoreCrewMemory memory(String crew, boolean personScope, boolean mootRead) {
        var props = mock(AgentProperties.class);
        when(props.crew()).thenReturn(Optional.ofNullable(crew));
        var mem = mock(AgentProperties.Memory.class);
        when(mem.mootRead()).thenReturn(mootRead);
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
    void recallFormatsTheCrewsFactsAndAsksTheStoreForTheCrewsScopeAndTheMoots() throws Exception {
        answers.put("/v1/memory/recall", "{\"hits\":[{\"fact\":{\"id\":\"gpu/rig0\",\"text\":\"RTX 5090, 32 GB\","
                + "\"attributes\":{\"topic\":\"gpu\",\"key\":\"rig0\"}},\"relevant\":true}]}");
        String out = memory("alpha", false).recallForContext("what GPU is on rig0?", null);
        assertTrue(out.contains("## Crew Working Memory\n"), out);
        assertTrue(out.contains("- [gpu] rig0 = RTX 5090, 32 GB\n"), out);
        assertTrue(out.endsWith("This crew does not keep facts about people.\n"), out);
        Seen call = seen.get(0);
        assertEquals("Bearer " + TOKEN, call.auth());
        JsonNode body = mapper.readTree(call.body());
        assertEquals("crew", body.path("scope").path("scope").asText());
        assertEquals("alpha", body.path("scope").path("ref").asText());
        assertEquals(8, body.path("query").path("k").asInt());
        assertFalse(call.body().contains(TOKEN), "the token authenticates the pod; it is never in a body");
        JsonNode moot = mapper.readTree(seen.get(1).body()).path("scope");
        assertEquals("moot", moot.path("scope").asText());
        assertFalse(moot.has("ref"), "the Moot's scope names nothing");
    }

    /** The agents of a crew-only sub-crew never ask for the Moot's memory: only their own crew's scope is read. */
    @Test
    void aCrewOnlyAgentNeverAsksTheStoreForTheMootsScope() throws Exception {
        answers.put("/v1/memory/recall", "{\"hits\":[]}");
        memory("alpha", false, false).recallForContext("q", null);
        assertFalse(seen.isEmpty());
        for (Seen call : seen) {
            assertEquals("crew", mapper.readTree(call.body()).path("scope").path("scope").asText());
        }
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
        List<String> scopes = seen.stream().map(Seen::body).toList();
        assertEquals(3, scopes.size(), "one recall for the crew, one for the person, one for the Moot");
        JsonNode person = mapper.readTree(scopes.get(1));
        assertEquals("person", person.path("scope").path("scope").asText());
        assertEquals(ALICE, person.path("scope").path("ref").asText());
        seen.clear();
        memory("alpha", false).recallForContext("q", alice());
        assertEquals(2, seen.size(), "a crew that keeps no facts about people never asks for a person's");
        assertTrue(seen.stream().noneMatch(s -> s.body().contains("\"person\"")));
        seen.clear();
        memory("alpha", true).recallForContext("q", new Principal(Principal.KIND_ANONYMOUS, null, null, null));
        assertEquals(2, seen.size(), "an anonymous turn gets the crew's and the Moot's scope only");
        assertTrue(seen.stream().noneMatch(s -> s.body().contains("\"person\"")));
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
        assertEquals(1, seen.stream().filter(s -> s.assertion() != null && s.path().endsWith("/recall")).count(),
                "only the person's recall carries the assertion");
        assertEquals(2, seen.stream().filter(s -> s.assertion() != null && s.path().endsWith("/write")).count());
    }

    @Test
    void aTurnWithNoAssertionHasNoPersonScopeAndLinksNoFactToAPerson() throws Exception {
        var memory = memory("alpha", true);
        memory.recallForContext("q", aliceWithoutAssertion());
        assertEquals(2, seen.size(), "no person recall: the store would refuse it");
        assertTrue(seen.stream().noneMatch(s -> s.body().contains("\"person\"")));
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
        when(mem.mootRead()).thenReturn(true);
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

    private static String hit(String topic, String key, String text) {
        return "{\"fact\":{\"id\":\"" + topic + "/" + key + "\",\"text\":\"" + text
                + "\",\"attributes\":{\"topic\":\"" + topic + "\",\"key\":\"" + key + "\"}}}";
    }

    /** Answers a recall by the scope the request names. */
    private void answerRecallsByScope(Map<String, String> hitsByScope) {
        server.removeContext("/");
        server.createContext("/", exchange -> {
            String body = new String(exchange.getRequestBody().readAllBytes(), StandardCharsets.UTF_8);
            String path = exchange.getRequestURI().getPath();
            seen.add(new Seen(exchange.getRequestMethod(), path, exchange.getRequestHeaders().getFirst("Authorization"), body,
                    exchange.getRequestHeaders().getFirst(MootStoreClient.PERSON_ASSERTION_HEADER)));
            String scope = body.isEmpty() ? "" : mapper.readTree(body).path("scope").path("scope").asText();
            String answer = path.endsWith("/recall") ? hitsByScope.get(scope) : answers.getOrDefault(path, "{}");
            int status = answer == null ? 503 : 200;
            byte[] out = (answer == null ? "{}" : answer).getBytes(StandardCharsets.UTF_8);
            exchange.sendResponseHeaders(status, out.length);
            exchange.getResponseBody().write(out);
            exchange.close();
        });
    }

    @Test
    void theMootsCrewsAndPersonsFactsAreShownInThreeSectionsInThatOrder() {
        answerRecallsByScope(Map.of(
                "moot", "{\"hits\":[" + hit("env", "region", "eu-west") + "]}",
                "crew", "{\"hits\":[" + hit("gpu", "rig0", "RTX") + "]}",
                "person", "{\"hits\":[" + hit("style", "tone", "terse") + "]}"));
        String out = memory("alpha", true).recallForContext("q", alice());
        int moot = out.indexOf("## Shared Moot Memory");
        int crew = out.indexOf("## Crew Working Memory");
        int person = out.indexOf("## Facts About The Person Asking");
        assertTrue(moot >= 0 && moot < crew && crew < person, out);
        assertTrue(out.contains("- [env] region = eu-west\n"), out);
    }

    @Test
    void aMootWithNoFactsAddsNoSection() {
        answerRecallsByScope(Map.of("moot", "{\"hits\":[]}", "crew", "{\"hits\":[" + hit("a", "b", "c") + "]}"));
        String out = memory("alpha", false).recallForContext("q", null);
        assertFalse(out.contains("Shared Moot Memory"), out);
        assertTrue(out.contains("## Crew Working Memory"), out);
    }

    @Test
    void oneScopeFailingDoesNotTakeTheOthersAway() {
        // the Moot's recall fails (503), the crew's and the person's answer
        answerRecallsByScope(Map.of("crew", "{\"hits\":[" + hit("a", "b", "crew-fact") + "]}",
                "person", "{\"hits\":[" + hit("c", "d", "person-fact") + "]}"));
        String out = memory("alpha", true).recallForContext("q", alice());
        assertTrue(out.contains("crew-fact") && out.contains("person-fact"), out);
        assertFalse(out.contains("Shared Moot Memory"), out);
        // the person's recall fails (refused assertion), the others answer
        seen.clear();
        answerRecallsByScope(Map.of("moot", "{\"hits\":[" + hit("e", "f", "moot-fact") + "]}",
                "crew", "{\"hits\":[" + hit("a", "b", "crew-fact") + "]}"));
        out = memory("alpha", true).recallForContext("q", alice());
        assertTrue(out.contains("moot-fact") && out.contains("crew-fact"), out);
        assertFalse(out.contains("## Facts About The Person Asking"), out);
    }

    @Test
    void theAgentNeverWritesTheMootsScope() throws Exception {
        memory("alpha", true).persistDirectives("REMEMBER: a | b | c\nREMEMBER_PERSON: d | e | f", "agent", "t", alice());
        for (Seen s : seen) {
            if (s.path().equals("/v1/memory/write")) {
                assertFalse("moot".equals(mapper.readTree(s.body()).path("scope").path("scope").asText()));
            }
        }
    }

    @Test
    void aLongTurnStillForwardsTheAssertionItWasHandedUnchanged() {
        // The runtime holds no clock for the assertion: the store alone says when it ran out, so a turn
        // that runs for minutes keeps writing person memory for as long as the door's assertion lives.
        var memory = memory("alpha", true);
        for (int round = 0; round < 3; round++) {
            assertEquals(1, memory.persistDirectives("REMEMBER_PERSON: d | e | f" + round, "agent", "t", alice()));
        }
        assertEquals(3, seen.stream().filter(s -> ASSERTION.equals(s.assertion())).count());
    }

    @Test
    void anExpiredAssertionIsRefusedByTheStoreAndKeepsNothingWithoutFailingTheTurn() {
        statuses.put("/v1/memory/write", 403);
        statuses.put("/v1/memory/recall", 403);
        var memory = memory("alpha", true);
        assertEquals(0, memory.persistDirectives("REMEMBER_PERSON: d | e | f", "agent", "t", alice()));
        assertEquals("", memory.recallForContext("q", alice()));
    }

    private static Principal runnerOfTrial(String trial) {
        return new Principal("kubernetes", "kubernetes", ALICE, "fitness-runner", null, trial);
    }

    @Test
    void aTrialsTurnReadsAndWritesTheTrialScopeInPlaceOfTheCrewsAndNothingElseChanges() throws Exception {
        answers.put("/v1/memory/recall", "{\"hits\":[]}");
        var memory = memory("alpha", true);
        memory.recallForContext("q", runnerOfTrial("nightly-1-0"));
        assertEquals(2, seen.size(), "the trial's scope and the Moot's: no person scope, the runner is no person");
        JsonNode trial = mapper.readTree(seen.get(0).body()).path("scope");
        assertEquals("trial", trial.path("scope").asText());
        assertEquals("nightly-1-0", trial.path("ref").asText());
        assertEquals("moot", mapper.readTree(seen.get(1).body()).path("scope").path("scope").asText());
        seen.clear();
        assertEquals(1, memory.persistDirectives("REMEMBER: a | b | c", "agent", "t", runnerOfTrial("nightly-1-0")));
        JsonNode written = lastWrite().path("scope");
        assertEquals("trial", written.path("scope").asText());
        assertEquals("nightly-1-0", written.path("ref").asText());
        assertFalse(written.has("crew"), "the store takes the owner from the caller's own identity");
        assertTrue(seen.stream().noneMatch(s -> s.body().contains("\"alpha\"")), "the crew's scope is never named");
    }

    @Test
    void aTurnWithNoTrialOrABlankOneUsesTheCrewsScope() throws Exception {
        answers.put("/v1/memory/recall", "{\"hits\":[]}");
        var memory = memory("alpha", false);
        for (Principal p : new Principal[] {null, alice(), runnerOfTrial(null), runnerOfTrial(" ")}) {
            seen.clear();
            memory.recallForContext("q", p);
            JsonNode crew = mapper.readTree(seen.get(0).body()).path("scope");
            assertEquals("crew", crew.path("scope").asText());
            assertEquals("alpha", crew.path("ref").asText());
        }
        seen.clear();
        memory.persistDirectives("REMEMBER: a | b | c", "agent", "t", runnerOfTrial(null));
        assertEquals("crew", lastWrite().path("scope").path("scope").asText());
    }

    @Test
    void aTrialsPersonFactsStillGoToThePersonScope() throws Exception {
        var memory = memory("alpha", true);
        var asker = new Principal("oidc", "https://dex.example", ALICE, ALICE_NAME, ASSERTION, "nightly-1-0");
        memory.persistDirectives("REMEMBER_PERSON: d | e | f", "agent", "t", asker);
        assertEquals("person", lastWrite().path("scope").path("scope").asText());
    }
}
