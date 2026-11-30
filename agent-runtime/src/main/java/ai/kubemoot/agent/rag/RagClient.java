package ai.kubemoot.agent.rag;

import ai.kubemoot.agent.logging.LogContent;
import ai.kubemoot.agent.config.AgentProperties;
import com.fasterxml.jackson.databind.ObjectMapper;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

import jakarta.enterprise.context.ApplicationScoped;
import java.net.URI;
import java.net.http.HttpClient;
import java.net.http.HttpRequest;
import java.net.http.HttpResponse;
import java.time.Duration;
import java.util.ArrayList;
import java.util.HashMap;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.OptionalDouble;

/**
 * Client for querying RAG (Retrieval Augmented Generation) sources.
 */
@ApplicationScoped
public class RagClient {

    private static final Logger log = LoggerFactory.getLogger(RagClient.class);

    private final List<AgentProperties.RagSource> sources;
    private final HttpClient httpClient;
    private final ObjectMapper mapper;

    public RagClient(AgentProperties properties, ObjectMapper mapper) {
        this.sources = properties.ragSources().orElse(List.of());
        this.mapper = mapper;
        // HTTP/1.1, as ResumeSearchClient does: the default HTTP/2 client sends an h2c
        // upgrade the Python query service does not accept, and it answers 422
        // without the request body.
        this.httpClient = HttpClient.newBuilder()
                .version(HttpClient.Version.HTTP_1_1)
                .connectTimeout(Duration.ofSeconds(10))
                .build();
        log.info("Initialized RAG client with {} sources", sources.size());
        for (var source : sources) {
            if (source.threshold().isPresent() && floor(source).isEmpty()) {
                log.warn("RAG source {} has a threshold outside 0 to 1 ({}); sending no floor",
                        source.name(), source.threshold().get());
            }
        }
    }

    /** What a source gave back: its chunks, and whether the query service answered (an empty answer is a result, a failure is not). */
    private record SourceOutcome(AgentProperties.RagSource source, List<RagResult> results, boolean answered) {}

    /** The context line for a question no chunk matched, said only when every source answered and one had a floor. */
    static final String NO_MATCH_CONTEXT = "## Retrieved Context\n\nNo documentation matched the question.\n\n";

    public record RagResult(String source, String content, double score, Map<String, Object> metadata) {}

    public List<RagResult> query(String query) {
        return queryAll(query).stream().flatMap(outcome -> outcome.results().stream()).toList();
    }

    public String queryForContext(String query) {
        var outcomes = queryAll(query);
        var results = outcomes.stream().flatMap(outcome -> outcome.results().stream()).toList();
        if (!results.isEmpty()) return formatContext(results);
        return noChunkMatched(outcomes) ? NO_MATCH_CONTEXT : "";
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

    /** The /query body: the question and topK, plus the floor only when the source sets one. */
    static Map<String, Object> requestBody(AgentProperties.RagSource source, String query) {
        var body = new LinkedHashMap<String, Object>();
        body.put("query", query);
        body.put("top_k", source.topK());
        floor(source).ifPresent(threshold -> body.put("threshold", threshold));
        return body;
    }

    private SourceOutcome querySource(AgentProperties.RagSource source, String query) {
        if (log.isDebugEnabled()) {
            var floor = floor(source);
            log.debug("Querying RAG source {} with topK={} threshold={}", source.name(), source.topK(),
                    floor.isPresent() ? String.valueOf(floor.getAsDouble()) : "none");
        }
        try {
            var body = mapper.writeValueAsString(requestBody(source, query));
            var request = HttpRequest.newBuilder()
                    .uri(URI.create(source.endpoint() + "/query"))
                    .timeout(Duration.ofSeconds(30))
                    .header("Content-Type", "application/json")
                    .POST(HttpRequest.BodyPublishers.ofString(body))
                    .build();

            var response = httpClient.send(request, HttpResponse.BodyHandlers.ofString());
            if (response.statusCode() < 200 || response.statusCode() >= 300) {
                log.warn("RAG source {} answered HTTP {} ({})", source.name(), response.statusCode(),
                        LogContent.size(response.body()));
                LogContent.debug(log, "RAG source {} error body: {}", source.name(),
                        response.body().length() > 200 ? response.body().substring(0, 200) : response.body());
                return new SourceOutcome(source, List.of(), false);
            }
            var queryResponse = mapper.readValue(response.body(), QueryResponse.class);

            if (queryResponse.results() == null) return new SourceOutcome(source, List.of(), false);

            var results = queryResponse.results().stream()
                    .map(result -> new RagResult(source.name(), result.content(), result.score(),
                            result.metadata() != null ? result.metadata() : Map.of()))
                    .toList();
            logScores(source, results);
            return new SourceOutcome(source, results, true);
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
            log.warn("Failed to query RAG source {}: {}", source.name(), LogContent.reason(e));
            return new SourceOutcome(source, List.of(), false);
        } catch (Exception e) {
            log.warn("Failed to query RAG source {}: {}", source.name(), LogContent.reason(e));
            return new SourceOutcome(source, List.of(), false);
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
        var sb = new StringBuilder("## Retrieved Context\n\n");
        String currentSource = null;
        for (var result : results) {
            if (!result.source().equals(currentSource)) {
                currentSource = result.source();
                sb.append("### From: ").append(currentSource).append("\n\n");
            }
            String label = ChunkLabel.of(result.metadata());
            if (!label.isEmpty()) sb.append(label).append("\n");
            sb.append(result.content()).append("\n\n");
        }
        return sb.toString();
    }

    public Map<String, Boolean> healthCheck() {
        var health = new HashMap<String, Boolean>();
        for (var source : sources) {
            try {
                var request = HttpRequest.newBuilder()
                        .uri(URI.create(source.endpoint() + "/health"))
                        .timeout(Duration.ofSeconds(5))
                        .GET()
                        .build();
                var response = httpClient.send(request, HttpResponse.BodyHandlers.discarding());
                health.put(source.name(), response.statusCode() >= 200 && response.statusCode() < 300);
            } catch (InterruptedException e) {
                Thread.currentThread().interrupt();
                health.put(source.name(), false);
            } catch (Exception e) {
                health.put(source.name(), false);
            }
        }
        return health;
    }

    private record QueryResponse(List<QueryResult> results) {}
    private record QueryResult(String content, double score, Map<String, Object> metadata) {}
}
