package kubemoot.ai.mcpgateway.service;

import kubemoot.ai.mcpgateway.logging.LogContent;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.boot.autoconfigure.condition.ConditionalOnProperty;
import org.springframework.core.ParameterizedTypeReference;
import org.springframework.stereotype.Service;
import org.springframework.web.reactive.function.client.WebClient;
import kubemoot.ai.mcpgateway.config.McpGatewayProperties;
import kubemoot.ai.mcpgateway.model.ToolSearchResult;

import java.util.Collections;
import java.util.List;
import java.util.Map;

/**
 * Service for semantic tool search.
 * Queries the RAGSource query service via HTTP to find tools matching user intent.
 * This approach delegates all pgvector interactions to the query service.
 */
@Service
@ConditionalOnProperty(name = "mcp.gateway.tool-index.enabled", havingValue = "true")
public class ToolSearchService {

    private static final Logger log = LoggerFactory.getLogger(ToolSearchService.class);

    /** A scoped search asks the index for this many times the limit, and at least {@link #SCOPED_MIN_FETCH}. */
    private static final int SCOPED_OVERFETCH = 5;
    private static final int SCOPED_MIN_FETCH = 50;
    /** The most a scoped search asks the index for, however few the caller may use. */
    private static final int SCOPED_MAX_FETCH = 1600;

    private final WebClient webClient;
    private final McpGatewayProperties properties;

    public ToolSearchService(McpGatewayProperties properties) {
        this.properties = properties;
        String queryServiceUrl = properties.getToolIndex().getQueryServiceUrl();
        if (queryServiceUrl == null || queryServiceUrl.isBlank()) {
            log.warn("Tool index enabled but queryServiceUrl not configured");
            this.webClient = null;
        } else {
            log.info("Tool search service initialized with query service: {}", queryServiceUrl);
            this.webClient = WebClient.builder()
                .baseUrl(queryServiceUrl)
                .build();
        }
    }

    /**
     * Search for tools by natural language query.
     *
     * @param query Natural language description of desired tools
     * @param topK Maximum number of results to return
     * @return List of matching tools with scores
     */
    public List<ToolSearchResult> searchTools(String query, int topK) {
        return searchTools(query, topK, CallerScope.unrestricted());
    }

    /**
     * As {@link #searchTools(String, int)}, naming only the tools the caller may use. The index
     * knows nothing of callers and has no offset, so a scoped search asks for more than {@code topK},
     * keeps those the caller may use and, while fewer than {@code topK} are allowed and the index
     * still has more, asks again for twice as many. A page shorter than asked is not by itself the
     * end, because the query service may cap {@code top_k}: the search stops when a larger ask brings
     * no more results than the smaller one did (the index is exhausted, or the cap was reached), on an
     * empty page, at {@code topK} allowed results, or at {@link #SCOPED_MAX_FETCH} (a safety net).
     */
    public List<ToolSearchResult> searchTools(String query, int topK, CallerScope scope) {
        int wanted = topK > 0 ? topK : properties.getMetaTools().getMaxResultsPerSearch();
        if (scope.isUnrestricted()) {
            return fetchTools(query, wanted);
        }
        int fetch = Math.max(wanted * SCOPED_OVERFETCH, SCOPED_MIN_FETCH);
        int previousSize = -1;
        while (true) {
            List<ToolSearchResult> page = fetchTools(query, fetch);
            List<ToolSearchResult> allowed = page.stream()
                .filter(r -> scope.allows(r.serverName(), r.toolName()))
                .limit(wanted)
                .toList();
            boolean exhausted = page.isEmpty() || fetch >= SCOPED_MAX_FETCH
                || (page.size() < fetch && page.size() <= previousSize);
            if (allowed.size() >= wanted || exhausted) {
                return allowed;
            }
            previousSize = page.size();
            fetch = Math.min(fetch * 2, SCOPED_MAX_FETCH);
        }
    }

    private List<ToolSearchResult> fetchTools(String query, int topK) {
        if (webClient == null) {
            log.warn("Cannot search tools - query service not configured");
            return Collections.emptyList();
        }

        int effectiveTopK = topK > 0 ? topK : properties.getMetaTools().getMaxResultsPerSearch();

        log.debug("Searching tools (query {}, topK: {})", LogContent.size(query), effectiveTopK);
        LogContent.debug(log, "Tool search query: {}", query);

        try {
            QueryResponse response = webClient.post()
                .uri("/query")
                .bodyValue(Map.of(
                    "query", query,
                    "top_k", effectiveTopK
                ))
                .retrieve()
                .bodyToMono(QueryResponse.class)
                .block();

            if (response == null || response.results() == null) {
                return Collections.emptyList();
            }

            List<ToolSearchResult> results = response.results().stream()
                .map(r -> new ToolSearchResult(
                    getStringFromMetadata(r.metadata(), "server_name"),
                    getStringFromMetadata(r.metadata(), "tool_name"),
                    r.content(),
                    r.score(),
                    r.metadata()
                ))
                .toList();

            log.debug("Found {} matching tools", results.size());
            return results;

        } catch (Exception e) {
            log.error("Failed to search tools: {}", LogContent.reason(e));
            LogContent.debug(log, "Tool search failure detail", e);
            return Collections.emptyList();
        }
    }

    private String getStringFromMetadata(Map<String, Object> metadata, String key) {
        if (metadata == null) return "";
        Object value = metadata.get(key);
        return value != null ? value.toString() : "";
    }

    /**
     * Response from the RAGSource query service.
     */
    record QueryResponse(List<QueryResult> results) {}

    /**
     * Individual result from the query service.
     */
    record QueryResult(String content, double score, Map<String, Object> metadata) {}
}
