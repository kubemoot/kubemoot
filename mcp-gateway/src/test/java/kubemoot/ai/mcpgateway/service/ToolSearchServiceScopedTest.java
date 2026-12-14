package kubemoot.ai.mcpgateway.service;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import com.sun.net.httpserver.HttpExchange;
import com.sun.net.httpserver.HttpServer;
import kubemoot.ai.mcpgateway.config.McpGatewayProperties;
import kubemoot.ai.mcpgateway.model.ToolSearchResult;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;

import java.io.IOException;
import java.net.InetSocketAddress;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.concurrent.CopyOnWriteArrayList;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;

/** A scoped search keeps asking the index until the caller has its results or the index has no more. */
class ToolSearchServiceScopedTest {

    private static final int INDEXED = 400;
    private final ObjectMapper mapper = new ObjectMapper();
    private final List<Integer> asked = new CopyOnWriteArrayList<>();
    private HttpServer index;
    private ToolSearchService service;

    @BeforeEach
    void start() throws IOException {
        index = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        index.createContext("/query", this::query);
        index.start();
        var props = new McpGatewayProperties();
        props.getToolIndex().setQueryServiceUrl("http://127.0.0.1:" + index.getAddress().getPort());
        service = new ToolSearchService(props);
    }

    @AfterEach
    void stop() {
        index.stop(0);
    }

    private void query(HttpExchange exchange) throws IOException {
        JsonNode request = mapper.readTree(exchange.getRequestBody());
        int topK = request.path("top_k").asInt();
        asked.add(topK);
        List<Map<String, Object>> results = new ArrayList<>();
        for (int i = 0; i < Math.min(topK, INDEXED); i++) {
            results.add(Map.of("content", "tool " + i, "score", 1.0 - i / 1000.0,
                "metadata", Map.of("server_name", "srv", "tool_name", "tool-" + i)));
        }
        byte[] body = mapper.writeValueAsString(Map.of("results", results)).getBytes(StandardCharsets.UTF_8);
        exchange.getResponseHeaders().add("Content-Type", "application/json");
        exchange.sendResponseHeaders(200, body.length);
        exchange.getResponseBody().write(body);
        exchange.close();
    }

    private static CallerScope only(String... tools) {
        Set<String> allowed = Set.of(tools);
        return (server, tool) -> allowed.contains(tool);
    }

    @Test
    void aCallerAllowedFewOfManyToolsStillGetsThemWhenTheyRankFarDown() {
        List<ToolSearchResult> found = service.searchTools("q", 3, only("tool-300", "tool-350", "tool-399"));

        assertEquals(List.of("tool-300", "tool-350", "tool-399"), found.stream().map(ToolSearchResult::toolName).toList());
        assertTrue(asked.size() > 1, "one page was not enough, so the search asked again: " + asked);
    }

    @Test
    void theSearchStopsWhenTheIndexIsExhausted() {
        List<ToolSearchResult> found = service.searchTools("q", 3, only("tool-5"));

        assertEquals(1, found.size());
        assertTrue(asked.get(asked.size() - 1) > INDEXED, "the last ask was larger than the index: " + asked);
    }

    @Test
    void aCallerWithEnoughResultsOnTheFirstPageAsksOnce() {
        List<ToolSearchResult> found = service.searchTools("q", 2, only("tool-1", "tool-2"));

        assertEquals(2, found.size());
        assertEquals(1, asked.size());
    }

    @Test
    void anUnrestrictedSearchAsksForExactlyTheLimit() {
        service.searchTools("q", 4, CallerScope.unrestricted());

        assertEquals(List.of(4), asked);
    }
}
