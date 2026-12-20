package kubemoot.ai.mcpgateway.service;

import kubemoot.ai.mcpgateway.logging.LogContent;
import com.fasterxml.jackson.core.JsonProcessingException;
import com.fasterxml.jackson.databind.ObjectMapper;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.boot.autoconfigure.condition.ConditionalOnProperty;
import org.springframework.stereotype.Service;
import kubemoot.ai.mcpgateway.config.McpGatewayProperties;
import kubemoot.ai.mcpgateway.model.ToolInfo;
import kubemoot.ai.mcpgateway.model.ToolSearchResult;

import java.util.HashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.ConcurrentHashMap;
import java.util.concurrent.ConcurrentMap;
import java.util.concurrent.TimeoutException;

/**
 * Provides meta-tools for agent self-service tool discovery.
 * Meta-tools allow agents to search for and load MCP tools dynamically.
 */
@Service
@ConditionalOnProperty(name = "mcp.gateway.meta-tools.enabled", havingValue = "true")
public class MetaToolsService {

    private static final Logger log = LoggerFactory.getLogger(MetaToolsService.class);

    private static final String META_SERVER_ID = "_meta";

    // JSON schema field constants
    private static final String SCHEMA_TYPE = "type";
    private static final String SCHEMA_DESCRIPTION = "description";
    private static final String TYPE_STRING = "string";
    private static final String TYPE_OBJECT = "object";

    // Meta-tool name constants
    private static final String TOOL_SEARCH = "search_tools";
    private static final String TOOL_LOAD = "load_tools";

    // Response field constants
    private static final String FIELD_STATUS = "status";
    private static final String FIELD_MESSAGE = "message";
    private static final String FIELD_ERROR = "error";
    private static final String FIELD_QUERY = "query";
    private static final String FIELD_COUNT = "count";
    private static final String FIELD_SERVERS = "servers";

    private static final Map<String, Object> SEARCH_TOOLS_SCHEMA = Map.of(
        SCHEMA_TYPE, TYPE_OBJECT,
        "properties", Map.of(
            FIELD_QUERY, Map.of(
                SCHEMA_TYPE, TYPE_STRING,
                SCHEMA_DESCRIPTION, "Natural language description of the tools you're looking for"
            ),
            "top_k", Map.of(
                SCHEMA_TYPE, "integer",
                SCHEMA_DESCRIPTION, "Maximum number of results to return (default: 10)",
                "default", 10
            )
        ),
        "required", List.of(FIELD_QUERY)
    );

    private static final Map<String, Object> LOAD_TOOLS_SCHEMA = Map.of(
        SCHEMA_TYPE, TYPE_OBJECT,
        "properties", Map.of(
            FIELD_SERVERS, Map.of(
                SCHEMA_TYPE, "array",
                "items", Map.of(SCHEMA_TYPE, TYPE_STRING),
                SCHEMA_DESCRIPTION, "List of MCP server names to load tools from"
            )
        ),
        "required", List.of(FIELD_SERVERS)
    );

    private static final int MAX_REMEMBERED_FAILURES = 1000;

    private final ToolSearchService toolSearchService;
    private final McpClientManager clientManager;
    private final McpGatewayProperties properties;
    private final ObjectMapper objectMapper;
    private final CrewAsker crewAsker;
    /** The question asked of the discovery crew for a query that has not answered yet, by normalized query. */
    private final ConcurrentMap<String, CompletableFuture<String>> discoveriesInFlight = new ConcurrentHashMap<>();
    /** Why the crew's last question for a query went unanswered, reported once at the next empty search of it. */
    private final ConcurrentMap<String, CrewAsker.CrewAskException> discoveryFailures = new ConcurrentHashMap<>();

    public MetaToolsService(
            @Autowired(required = false) ToolSearchService toolSearchService,
            McpClientManager clientManager,
            McpGatewayProperties properties,
            ObjectMapper objectMapper,
            @Autowired(required = false) CrewAsker crewAsker) {
        this.toolSearchService = toolSearchService;
        this.clientManager = clientManager;
        this.properties = properties;
        this.objectMapper = objectMapper;

        this.crewAsker = properties.getMetaTools().getDiscovery().isEnabled() ? crewAsker : null;
        log.info(this.crewAsker != null ? "MetaToolsService initialized with a discovery crew"
            : "MetaToolsService initialized - discovery crew not configured");
    }

    /**
     * Returns the list of meta-tools available.
     */
    public List<ToolInfo> getMetaTools() {
        return List.of(
            new ToolInfo(
                TOOL_SEARCH,
                "Search for MCP tools by natural language description. Returns matching tools with relevance scores.",
                SEARCH_TOOLS_SCHEMA,
                META_SERVER_ID,
                META_SERVER_ID
            ),
            new ToolInfo(
                TOOL_LOAD,
                "Load tools from specified MCP servers. Returns the status of loading each server.",
                LOAD_TOOLS_SCHEMA,
                META_SERVER_ID,
                META_SERVER_ID
            )
        );
    }

    /**
     * Check if a tool name is a meta-tool.
     */
    public boolean isMetaTool(String toolName) {
        return TOOL_SEARCH.equals(toolName) || TOOL_LOAD.equals(toolName);
    }

    /**
     * Execute a meta-tool and return the result as a formatted string.
     *
     * @param toolName The meta-tool name
     * @param arguments The tool arguments
     * @return JSON string with the result
     */
    public String executeMetaTool(String toolName, Map<String, Object> arguments) {
        return executeMetaTool(toolName, arguments, CallerScope.unrestricted());
    }

    /**
     * As {@link #executeMetaTool(String, Map)}, for a caller that may use only the tools {@code scope}
     * allows: a search names no other tool, and a load counts and lists no other.
     */
    @SuppressWarnings("unchecked")
    public String executeMetaTool(String toolName, Map<String, Object> arguments, CallerScope scope) {
        try {
            Object result = switch (toolName) {
                case TOOL_SEARCH -> searchTools(
                    (String) arguments.get(FIELD_QUERY),
                    arguments.get("top_k") instanceof Number n ? n.intValue() : 10,
                    scope
                );
                case TOOL_LOAD -> loadTools(
                    (List<String>) arguments.get(FIELD_SERVERS),
                    scope
                );
                default -> throw new IllegalArgumentException("Unknown meta-tool: " + toolName);
            };
            return objectMapper.writeValueAsString(result);
        } catch (JsonProcessingException e) {
            log.error("Failed to serialize meta-tool result: {}", LogContent.reason(e));
            return "{\"error\": \"Failed to serialize result\"}";
        }
    }

    /**
     * Search for tools using semantic search.
     * If no results found and discovery is enabled, triggers the discovery agent.
     */
    private Object searchTools(String query, int topK, CallerScope scope) {
        if (toolSearchService == null) {
            return Map.of(
                FIELD_ERROR, "Tool search not available",
                FIELD_MESSAGE, "The tool index is not configured. Enable mcp.gateway.tool-index.enabled and configure query-service-url."
            );
        }

        log.info("Meta-tool search_tools called (query {}, topK: {})", LogContent.size(query), topK);
        LogContent.debug(log, "Meta-tool search_tools query: {}", query);

        int effectiveTopK = topK > 0 ? topK : properties.getMetaTools().getMaxResultsPerSearch();
        List<ToolSearchResult> results = scope.isUnrestricted()
            ? toolSearchService.searchTools(query, effectiveTopK)
            : toolSearchService.searchTools(query, effectiveTopK, scope);

        // If no results and discovery is enabled, ask the discovery crew
        if (results.isEmpty() && crewAsker != null) {
            LogContent.debug(log, "No tools found for '{}'", query);
            return askDiscoveryCrew(query);
        }

        return Map.of(
            "results", results.stream().map(r -> Map.of(
                "server", r.serverName(),
                "tool", r.toolName(),
                SCHEMA_DESCRIPTION, r.description(),
                "score", r.score()
            )).toList(),
            FIELD_COUNT, results.size()
        );
    }

    /**
     * Asks the discovery crew, through its Moot's door, to find MCP servers for a capability. The crew answers
     * on its own time and the search is retried. A question the door refuses, or cannot take, or that the crew
     * earlier ended with no answer, comes back as a plain unavailable result naming the reason.
     */
    private Object askDiscoveryCrew(String query) {
        String key = normalized(query);
        CrewAsker.CrewAskException earlier = discoveryFailures.remove(key);
        if (earlier != null) {
            return unavailable(earlier, query);
        }
        CompletableFuture<String> mine = new CompletableFuture<>();
        if (discoveriesInFlight.putIfAbsent(key, mine) == null) {
            try {
                crewAsker.ask("Find MCP servers that provide tools for: " + query)
                    .whenComplete((answer, error) -> finishDiscovery(key, mine, answer, error));
            } catch (CrewAsker.CrewAskException e) {
                discoveriesInFlight.remove(key, mine);
                return unavailable(e, query);
            }
        }
        return Map.of(
            FIELD_STATUS, "searching",
            FIELD_MESSAGE, "No tools found. The discovery crew is searching catalogs for matching MCP servers. Retry in 30-60 seconds.",
            FIELD_QUERY, query,
            FIELD_COUNT, 0
        );
    }

    private void finishDiscovery(String key, CompletableFuture<String> mine, String answer, Throwable error) {
        if (error == null) {
            log.info("Discovery crew answered ({})", LogContent.size(answer));
            mine.complete(answer);
        } else {
            Throwable cause = error.getCause() != null ? error.getCause() : error;
            CrewAsker.CrewAskException failure = asFailure(cause);
            if (discoveryFailures.size() >= MAX_REMEMBERED_FAILURES) {
                discoveryFailures.clear();
            }
            discoveryFailures.put(key, failure);
            log.warn("Discovery crew gave no answer: {}", failure.reason().label());
            mine.completeExceptionally(failure);
        }
        discoveriesInFlight.remove(key, mine);
    }

    private static CrewAsker.CrewAskException asFailure(Throwable cause) {
        if (cause instanceof CrewAsker.CrewAskException c) {
            return c;
        }
        String detail = cause instanceof TimeoutException ? "the safety net ended the wait" : cause.getClass().getSimpleName();
        return new CrewAsker.CrewAskException(CrewAsker.Reason.NO_ANSWER, detail);
    }

    private static String normalized(String query) {
        return query == null ? "" : query.trim().toLowerCase(Locale.ROOT).replaceAll("\\s+", " ");
    }

    private static Map<String, Object> unavailable(CrewAsker.CrewAskException failure, String query) {
        return Map.of(
            FIELD_STATUS, "unavailable",
            "reason", failure.reason().label(),
            FIELD_MESSAGE, "Discovery is unavailable: " + failure.getMessage(),
            FIELD_QUERY, query,
            FIELD_COUNT, 0
        );
    }

    /**
     * Load tools from specified MCP servers.
     */
    private Object loadTools(List<String> serverNames, CallerScope scope) {
        if (serverNames == null || serverNames.isEmpty()) {
            return Map.of(FIELD_ERROR, "No servers specified");
        }

        log.info("Meta-tool load_tools called for servers: {}", serverNames);

        Map<String, Object> results = new HashMap<>();
        for (String serverName : serverNames) {
            try {
                List<ToolInfo> tools = usable(clientManager.getToolsForServer(serverName), scope);
                if (!tools.isEmpty()) {
                    results.put(serverName, Map.of(
                        FIELD_STATUS, "loaded",
                        "toolCount", tools.size(),
                        "tools", tools.stream().map(ToolInfo::name).toList()
                    ));
                } else {
                    results.put(serverName, Map.of(
                        FIELD_STATUS, "empty",
                        FIELD_MESSAGE, "Server found but no tools available"
                    ));
                }
            } catch (Exception e) {
                results.put(serverName, Map.of(
                    FIELD_STATUS, FIELD_ERROR,
                    FIELD_MESSAGE, e.getMessage()
                ));
            }
        }

        return Map.of(FIELD_SERVERS, results);
    }

    /** The tools of a server the caller may use; a server the caller may use none of looks like one with no tools. */
    private static List<ToolInfo> usable(List<ToolInfo> tools, CallerScope scope) {
        if (tools == null) {
            return List.of();
        }
        return tools.stream().filter(t -> scope.allows(t.serverName(), t.name())).toList();
    }
}
