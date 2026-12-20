package ai.kubemoot.agent.rag;

import ai.kubemoot.agent.logging.LogContent;
import ai.kubemoot.agent.config.AgentProperties;
import ai.kubemoot.agent.mcp.McpClientService;
import ai.kubemoot.agent.prompt.PromptFiles;
import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import io.modelcontextprotocol.client.McpClient;
import io.modelcontextprotocol.client.McpSyncClient;
import io.modelcontextprotocol.client.transport.HttpClientStreamableHttpTransport;
import io.modelcontextprotocol.json.schema.jackson2.DefaultJsonSchemaValidator;
import io.modelcontextprotocol.spec.McpSchema;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

import jakarta.annotation.PreDestroy;
import jakarta.enterprise.context.ApplicationScoped;
import java.net.URI;
import java.net.http.HttpClient;
import java.time.Duration;
import java.util.ArrayList;
import java.util.HashMap;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.OptionalDouble;
import java.util.concurrent.ConcurrentHashMap;
import java.util.regex.Pattern;

/**
 * Client for querying RAG (Retrieval Augmented Generation) sources through the retrieval contract:
 * the MCP tool {@code <source>_search} at the source's endpoint (docs/reference/retrieval-contract.md).
 * The tool is the one an agent calls as a tool in the per-agent tool mode, so both modes use one
 * contract and any engine that serves it, Kubemoot's or an external one, can answer. It uses the
 * runtime's MCP client with the JSON mapper handed to it, so nothing is found by ServiceLoader, which
 * the native image does not register.
 */
@ApplicationScoped
public class RagClient {

    private static final Logger log = LoggerFactory.getLogger(RagClient.class);

    private static final Duration CONNECT_TIMEOUT = Duration.ofSeconds(10);
    private static final Duration CALL_TIMEOUT = Duration.ofSeconds(30);
    private static final Duration HEALTH_TIMEOUT = Duration.ofSeconds(5);

    private final List<AgentProperties.RagSource> sources;
    private final ObjectMapper mapper;
    /** One connected MCP client per source, made when it is first asked and dropped when it fails. */
    private final Map<String, McpSyncClient> clients = new ConcurrentHashMap<>();

    public RagClient(AgentProperties properties, ObjectMapper mapper) {
        this.sources = properties.ragSources().orElse(List.of());
        this.mapper = mapper;
        keepTransportLogsFreeOfContent();
        log.info("Initialized RAG client with {} sources", sources.size());
        for (var source : sources) {
            if (source.threshold().isPresent() && floor(source).isEmpty()) {
                log.warn("RAG source {} has a threshold outside 0 to 1 ({}); sending no floor",
                        source.name(), source.threshold().get());
            }
        }
    }

    /**
     * The MCP SDK logs the body of a failed HTTP answer at debug, and an engine's error body can quote the question.
     * Unless the content switch is on, its categories stay at info, so a debug level set for the whole process still
     * does not put a question in the logs.
     */
    private static void keepTransportLogsFreeOfContent() {
        if (!LogContent.enabled()) {
            java.util.logging.Logger.getLogger("io.modelcontextprotocol").setLevel(java.util.logging.Level.INFO);
        }
    }

    @PreDestroy
    void close() {
        clients.values().forEach(RagClient::closeQuietly);
        clients.clear();
    }

    /** What a source gave back: its chunks, and whether the query service answered (an empty answer is a result, a failure is not). */
    private record SourceOutcome(AgentProperties.RagSource source, List<RagResult> results, boolean answered) {}

    /** The context line for a question no chunk matched, said only when every source answered and one had a floor. */
    static String noMatchContext() {
        return PromptFiles.section(CONTEXT_FILE, "rag-heading") + "\n\n" + PromptFiles.section(CONTEXT_FILE, "rag-none") + "\n\n";
    }

    /** The prompt file that holds the headings of the context. */
    private static final String CONTEXT_FILE = "context-blocks.md";
    private static final String SOURCE = "source";

    public record RagResult(String source, String content, double score, Map<String, Object> metadata) {}

    public List<RagResult> query(String query) {
        return queryAll(query).stream().flatMap(outcome -> outcome.results().stream()).toList();
    }

    public String queryForContext(String query) {
        var outcomes = queryAll(query);
        var results = outcomes.stream().flatMap(outcome -> outcome.results().stream()).toList();
        if (!results.isEmpty()) return formatContext(results);
        return noChunkMatched(outcomes) ? noMatchContext() : "";
    }

    private List<SourceOutcome> queryAll(String query) {
        var outcomes = new ArrayList<SourceOutcome>();
        for (var source : sources) {
            if (source.topK() <= 0) continue;
            outcomes.add(querySource(source, query));
        }
        return outcomes;
    }

    /** True when the sources were asked, all answered, none returned a chunk, and one of them had a relevance floor. */
    private static boolean noChunkMatched(List<SourceOutcome> outcomes) {
        return !outcomes.isEmpty()
                && outcomes.stream().allMatch(SourceOutcome::answered)
                && outcomes.stream().anyMatch(outcome -> floor(outcome.source()).isPresent());
    }

    /** The source's relevance floor when it is set and within 0 to 1. */
    private static OptionalDouble floor(AgentProperties.RagSource source) {
        var threshold = source.threshold();
        if (threshold.isEmpty() || !(threshold.get() >= 0.0 && threshold.get() <= 1.0)) return OptionalDouble.empty();
        return OptionalDouble.of(threshold.get());
    }

    /** The tool arguments: the question and top_k, plus the floor only when the source sets one. */
    static Map<String, Object> requestBody(AgentProperties.RagSource source, String query) {
        var body = new LinkedHashMap<String, Object>();
        body.put("query", query);
        body.put("top_k", source.topK());
        floor(source).ifPresent(threshold -> body.put("threshold", threshold));
        return body;
    }

    /** The tool the source is searched through: its declared name, else {@code <source>_search}. */
    static String toolName(AgentProperties.RagSource source) {
        return source.tool().filter(name -> !name.isBlank()).orElse(source.name() + "_search");
    }

    /** The source's MCP endpoint: the one the operator gives, else the MCP path of its query service. */
    static String mcpEndpoint(AgentProperties.RagSource source) {
        return source.mcpEndpoint().filter(url -> !url.isBlank()).orElse(source.endpoint() + "/mcp");
    }

    private SourceOutcome querySource(AgentProperties.RagSource source, String query) {
        if (log.isDebugEnabled()) {
            var floor = floor(source);
            log.debug("Querying RAG source {} with topK={} threshold={}", source.name(), source.topK(),
                    floor.isPresent() ? String.valueOf(floor.getAsDouble()) : "none");
        }
        try {
            var result = client(source).callTool(
                    new McpSchema.CallToolRequest(toolName(source), requestBody(source, query)));
            if (Boolean.TRUE.equals(result.isError())) {
                log.warn("RAG source {} answered with a tool error ({})", source.name(), LogContent.size(textOf(result)));
                return new SourceOutcome(source, List.of(), false);
            }
            var results = passages(source, result);
            if (results == null) return new SourceOutcome(source, List.of(), false);
            logScores(source, results);
            return new SourceOutcome(source, results, true);
        } catch (Exception e) {
            // The connection may be the fault: drop it so the next question connects again.
            drop(source);
            if (e instanceof InterruptedException) Thread.currentThread().interrupt();
            log.warn("Failed to query RAG source {}: {}", source.name(), failureLine(e));
            LogContent.debug(log, "RAG source {} error detail: {}", source.name(), detail(e));
            return new SourceOutcome(source, List.of(), false);
        }
    }

    /** Where a transport's message starts quoting the answer's body, which can quote the question. */
    private static final Pattern BODY = Pattern.compile("(?i)[,;]?\\s*(response )?\\bbody\\s*[:=].*", Pattern.DOTALL);
    /** A quoted value inside a message (a token Jackson could not read, an input string), which can quote content. */
    private static final Pattern QUOTED = Pattern.compile("'[^']*'|\"[^\"]*\"");
    private static final Pattern WHITESPACE = Pattern.compile("\\s+");
    private static final int CAUSE_CHARS = 160;
    /** The most causes named, so a chain that loops back on itself still ends. */
    private static final int MAX_CAUSES = 8;
    private static final int DETAIL_CHARS = 200;

    /**
     * Why a query failed, for a line that must not carry content: each cause in the chain, outermost first, as its
     * class and its message ({@code McpTransportException: Failed to send <- InvalidDefinitionException: ...}). A
     * transport's message is cut where it starts quoting the answer's body, a JSON failure gives its message
     * without the quoted source, and a quoted value in a message is replaced by {@code '...'}, because each can quote
     * the question; the whole messages are left to {@link #detail},
     * which is logged only with the content switch on. No stack.
     */
    static String failureLine(Throwable failure) {
        var line = new StringBuilder();
        int depth = 0;
        for (Throwable cause = failure; cause != null && depth < MAX_CAUSES; cause = cause.getCause(), depth++) {
            if (!line.isEmpty()) line.append(" <- ");
            line.append(cause.getClass().getSimpleName());
            var message = causeMessage(cause);
            if (!message.isEmpty()) line.append(": ").append(message);
        }
        return line.toString();
    }

    /** One cause's message on one line, without a quoted body, cut short; empty when it has none. */
    private static String causeMessage(Throwable cause) {
        var reason = LogContent.reason(cause);
        if (reason == null) return "";
        var unquoted = QUOTED.matcher(BODY.matcher(reason).replaceFirst("")).replaceAll("'...'");
        var message = WHITESPACE.matcher(unquoted).replaceAll(" ").strip();
        return message.length() > CAUSE_CHARS ? message.substring(0, CAUSE_CHARS) + "..." : message;
    }

    /** The messages of the whole failure, which can quote the engine's answer, cut to a short line. */
    private static String detail(Throwable failure) {
        var messages = new StringBuilder();
        for (Throwable cause = failure; cause != null; cause = cause.getCause()) {
            if (cause.getMessage() != null) messages.append(cause.getMessage()).append(" | ");
        }
        return messages.length() > DETAIL_CHARS ? messages.substring(0, DETAIL_CHARS) : messages.toString();
    }

    /** The passages of a tool answer, or null when the answer does not carry the contract's passages. */
    private List<RagResult> passages(AgentProperties.RagSource source, McpSchema.CallToolResult result) {
        if (result.structuredContent() == null) {
            log.warn("RAG source {} answered without structured passages; it does not meet the retrieval contract",
                    source.name());
            return null;
        }
        JsonNode list = mapper.valueToTree(result.structuredContent()).path("passages");
        if (!list.isArray()) {
            log.warn("RAG source {} answered without a passages list", source.name());
            return null;
        }
        var results = new ArrayList<RagResult>();
        for (JsonNode passage : list) {
            results.add(new RagResult(source.name(), passage.path("text").asText(""), passage.path("score").asDouble(0.0),
                    metadataOf(passage)));
        }
        return results;
    }

    /** What the indexer stored with the passage, which labels it; the contract's source and link stand in when there is none. */
    private Map<String, Object> metadataOf(JsonNode passage) {
        var metadata = new LinkedHashMap<String, Object>();
        JsonNode stored = passage.path("metadata");
        if (stored.isObject()) {
            stored.fields().forEachRemaining(field -> metadata.put(field.getKey(), mapper.convertValue(field.getValue(), Object.class)));
        }
        if (metadata.isEmpty()) {
            if (passage.hasNonNull(SOURCE)) metadata.put("file_path", passage.get(SOURCE).asText());
            if (passage.hasNonNull("link")) metadata.put("link", passage.get("link").asText());
        }
        return metadata;
    }

    private static String textOf(McpSchema.CallToolResult result) {
        return result.content().stream()
                .filter(McpSchema.TextContent.class::isInstance)
                .map(content -> ((McpSchema.TextContent) content).text())
                .findFirst().orElse("");
    }

    /** The source's connected client, made on first use. */
    private McpSyncClient client(AgentProperties.RagSource source) {
        return clients.computeIfAbsent(source.name(), name -> connect(source, CALL_TIMEOUT));
    }

    /** An MCP endpoint split the way the SDK's transport takes it: the server's origin, and the path on it. */
    record EndpointParts(String origin, String path) {}

    /**
     * The transport's builder takes a base URI and resolves its own endpoint path against it, {@code /mcp} unless
     * told otherwise, so a source served under a path ({@code http://query:8000/sources/docs/mcp}) would be asked at
     * {@code http://query:8000/mcp}. The whole URL is the endpoint: its origin is the base and the rest the path,
     * {@code /} when it has none. A URL without a scheme or a server is refused, and the refusal is logged as the
     * query's failure.
     */
    static EndpointParts endpointParts(String url) {
        var uri = URI.create(url);
        if (uri.getScheme() == null || uri.getRawAuthority() == null) {
            throw new IllegalArgumentException("an MCP endpoint must be an absolute http(s) URL");
        }
        var path = uri.getRawPath() == null || uri.getRawPath().isEmpty() ? "/" : uri.getRawPath();
        if (uri.getRawQuery() != null) path += "?" + uri.getRawQuery();
        return new EndpointParts(uri.getScheme() + "://" + uri.getRawAuthority(), path);
    }

    private McpSyncClient connect(AgentProperties.RagSource source, Duration requestTimeout) {
        var endpoint = endpointParts(mcpEndpoint(source));
        var transport = HttpClientStreamableHttpTransport.builder(endpoint.origin())
                .endpoint(endpoint.path())
                // HTTP/1.1, as ResumeSearchClient does: the default HTTP/2 client sends an h2c upgrade the
                // Python query service does not accept, and it answers 422 without the request body.
                .customizeClient(builder -> builder.version(HttpClient.Version.HTTP_1_1).connectTimeout(CONNECT_TIMEOUT))
                .jsonMapper(McpClientService.MCP_JSON)
                .build();
        var client = McpClient.sync(transport)
                .requestTimeout(requestTimeout)
                .jsonSchemaValidator(new DefaultJsonSchemaValidator(mapper))
                .build();
        try {
            client.initialize();
        } catch (RuntimeException e) {
            closeQuietly(client);
            throw e;
        }
        return client;
    }

    private void drop(AgentProperties.RagSource source) {
        var stale = clients.remove(source.name());
        if (stale != null) closeQuietly(stale);
    }

    private static void closeQuietly(McpSyncClient client) {
        try {
            client.close();
        } catch (RuntimeException e) {
            log.debug("Closing an MCP client failed: {}", LogContent.reason(e));
        }
    }

    /** Each returned chunk's score, so a floor can be chosen from the scores real questions get. No content. */
    private static void logScores(AgentProperties.RagSource source, List<RagResult> results) {
        if (!log.isDebugEnabled()) return;
        log.debug("RAG source {} returned {} chunks", source.name(), results.size());
        for (int rank = 0; rank < results.size(); rank++) {
            log.debug("RAG source {} chunk {} score={}", source.name(), rank + 1,
                    String.format(java.util.Locale.ROOT, "%.4f", results.get(rank).score()));
        }
    }

    /** The prompt section for the retrieved chunks: grouped by source, each chunk under a line naming its document. */
    static String formatContext(List<RagResult> results) {
        if (results.isEmpty()) return "";
        var sb = new StringBuilder(PromptFiles.section(CONTEXT_FILE, "rag-heading")).append("\n\n");
        String currentSource = null;
        for (var result : results) {
            if (!result.source().equals(currentSource)) {
                currentSource = result.source();
                sb.append(PromptFiles.render(CONTEXT_FILE, "rag-source", Map.of(SOURCE, currentSource))).append("\n\n");
            }
            String label = ChunkLabel.of(result.metadata());
            if (!label.isEmpty()) sb.append(label).append("\n");
            sb.append(result.content()).append("\n\n");
        }
        return sb.toString();
    }

    /** Whether each source answers as an MCP server that lists its search tool. */
    public Map<String, Boolean> healthCheck() {
        var health = new HashMap<String, Boolean>();
        for (var source : sources) {
            McpSyncClient client = null;
            try {
                client = connect(source, HEALTH_TIMEOUT);
                var tool = toolName(source);
                health.put(source.name(), client.listTools().tools().stream().anyMatch(t -> tool.equals(t.name())));
            } catch (Exception e) {
                if (e instanceof InterruptedException) Thread.currentThread().interrupt();
                health.put(source.name(), false);
            } finally {
                if (client != null) closeQuietly(client);
            }
        }
        return health;
    }
}
