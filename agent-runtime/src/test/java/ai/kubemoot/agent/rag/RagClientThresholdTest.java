package ai.kubemoot.agent.rag;

import ai.kubemoot.agent.config.AgentProperties;
import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import com.sun.net.httpserver.HttpServer;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.Test;

import java.io.IOException;
import java.net.InetSocketAddress;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.List;
import java.util.Optional;
import java.util.concurrent.CopyOnWriteArrayList;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.when;

/** The per-source relevance floor: sent only when set, and an empty answer is said plainly. */
class RagClientThresholdTest {

    private static final String ONE_CHUNK = "{\"results\":[{\"content\":\"kubectl apply\",\"score\":0.82,"
            + "\"metadata\":{\"file_path\":\"docs/kubectl.md\"}}]}";
    private static final String NO_CHUNKS = "{\"results\":[]}";

    private final ObjectMapper mapper = new ObjectMapper();
    private final List<HttpServer> servers = new ArrayList<>();
    private final List<String> bodies = new CopyOnWriteArrayList<>();

    @AfterEach
    void stopServers() {
        servers.forEach(server -> server.stop(0));
    }

    /** A query service stand-in that records each request body and answers with the given status and body. */
    private String queryService(int status, String response) throws IOException {
        var server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        server.createContext("/query", exchange -> {
            bodies.add(new String(exchange.getRequestBody().readAllBytes(), StandardCharsets.UTF_8));
            byte[] out = response.getBytes(StandardCharsets.UTF_8);
            exchange.getResponseHeaders().add("Content-Type", "application/json");
            exchange.sendResponseHeaders(status, out.length);
            exchange.getResponseBody().write(out);
            exchange.close();
        });
        server.start();
        servers.add(server);
        return "http://127.0.0.1:" + server.getAddress().getPort();
    }

    private static AgentProperties.RagSource source(String name, String endpoint, Optional<Double> threshold) {
        return new AgentProperties.RagSource() {
            @Override public String name() { return name; }
            @Override public String endpoint() { return endpoint; }
            @Override public int topK() { return 4; }
            @Override public Optional<Double> threshold() { return threshold; }
        };
    }

    private RagClient client(AgentProperties.RagSource... sources) {
        var properties = mock(AgentProperties.class);
        when(properties.ragSources()).thenReturn(Optional.of(List.of(sources)));
        return new RagClient(properties, mapper);
    }

    private JsonNode onlyBody() throws IOException {
        assertEquals(1, bodies.size());
        return mapper.readTree(bodies.get(0));
    }

    @Test
    void anUnsetThresholdSendsNoFloor() throws Exception {
        var client = client(source("docs", queryService(200, ONE_CHUNK), Optional.empty()));
        client.queryForContext("how do I apply");
        var body = onlyBody();
        assertFalse(body.has("threshold"));
        assertEquals(4, body.get("top_k").asInt());
        assertEquals("how do I apply", body.get("query").asText());
    }

    @Test
    void aSetThresholdIsSentWithTheQuery() throws Exception {
        var client = client(source("docs", queryService(200, ONE_CHUNK), Optional.of(0.35)));
        client.queryForContext("q");
        assertEquals(0.35, onlyBody().get("threshold").asDouble(), 1e-9);
    }

    @Test
    void zeroAndOneAreValidFloors() {
        for (double value : new double[] {0.0, 1.0}) {
            var body = RagClient.requestBody(source("s", "http://x", Optional.of(value)), "q");
            assertEquals(value, (double) body.get("threshold"), 0.0);
        }
    }

    @Test
    void aThresholdOutsideZeroToOneIsNotSent() {
        for (double value : new double[] {-0.1, 1.01, Double.NaN, Double.POSITIVE_INFINITY}) {
            var body = RagClient.requestBody(source("s", "http://x", Optional.of(value)), "q");
            assertFalse(body.containsKey("threshold"), "value " + value);
        }
    }

    @Test
    void chunksThatPassAreInjectedAsBefore() throws Exception {
        var client = client(source("docs", queryService(200, ONE_CHUNK), Optional.of(0.5)));
        String context = client.queryForContext("q");
        assertTrue(context.startsWith("## Retrieved Context\n\n### From: docs\n\n"));
        assertTrue(context.contains("kubectl apply"));
        assertFalse(context.contains("No documentation matched"));
    }

    @Test
    void zeroChunksFromAFlooredSourceSaysNoDocumentationMatched() throws Exception {
        var client = client(source("docs", queryService(200, NO_CHUNKS), Optional.of(0.9)));
        assertEquals(RagClient.NO_MATCH_CONTEXT, client.queryForContext("describe the databases"));
        assertEquals("## Retrieved Context\n\nNo documentation matched the question.\n\n", RagClient.NO_MATCH_CONTEXT);
    }

    @Test
    void zeroChunksWithoutAnyFloorStaysSilentAsToday() throws Exception {
        var client = client(source("docs", queryService(200, NO_CHUNKS), Optional.empty()));
        assertEquals("", client.queryForContext("q"));
    }

    @Test
    void aFailedQueryIsNotReportedAsNoMatch() throws Exception {
        var client = client(source("docs", queryService(500, "boom"), Optional.of(0.9)));
        assertEquals("", client.queryForContext("q"));
    }

    @Test
    void anUnparseableAnswerIsNotReportedAsNoMatch() throws Exception {
        var client = client(source("docs", queryService(200, "not json"), Optional.of(0.9)));
        assertEquals("", client.queryForContext("q"));
    }

    @Test
    void oneSourceFailingKeepsTheNoMatchSentenceOut() throws Exception {
        var client = client(
                source("floored", queryService(200, NO_CHUNKS), Optional.of(0.9)),
                source("broken", queryService(503, "down"), Optional.empty()));
        assertEquals("", client.queryForContext("q"));
    }

    @Test
    void aFlooredSourceThatMatchesNothingDoesNotHideAnotherSourcesChunks() throws Exception {
        var client = client(
                source("floored", queryService(200, NO_CHUNKS), Optional.of(0.9)),
                source("open", queryService(200, ONE_CHUNK), Optional.empty()));
        String context = client.queryForContext("q");
        assertTrue(context.contains("### From: open"));
        assertFalse(context.contains("floored"));
        assertFalse(context.contains("No documentation matched"));
    }

    @Test
    void sourcesWithoutTopKAreNeverAskedSoTheyCannotTriggerTheSentence() {
        var skipped = new AgentProperties.RagSource() {
            @Override public String name() { return "off"; }
            @Override public String endpoint() { return "http://127.0.0.1:1"; }
            @Override public int topK() { return 0; }
            @Override public Optional<Double> threshold() { return Optional.of(0.9); }
        };
        assertEquals("", client(skipped).queryForContext("q"));
    }
}
