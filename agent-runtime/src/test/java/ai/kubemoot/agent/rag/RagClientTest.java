package ai.kubemoot.agent.rag;

import ai.kubemoot.agent.config.AgentProperties;
import com.fasterxml.jackson.databind.ObjectMapper;
import org.junit.jupiter.api.Tag;
import org.junit.jupiter.api.Test;

import java.io.IOException;
import java.util.List;
import java.util.Map;
import java.util.Optional;

import static org.junit.jupiter.api.Assertions.*;

/**
 * Tests for RagClient context building and query formatting.
 * Uses plain JUnit 5 (no @QuarkusTest) to avoid Ollama dependency in CI.
 *
 * Note: RagClient uses java.net.http.HttpClient internally, so we test the
 * formatting/context-building logic and error handling rather than mocking HTTP.
 * The querySource method catches all exceptions and returns empty lists, making
 * it safe to test with unreachable endpoints.
 */
@Tag("medium")
class RagClientTest {

    private final ObjectMapper mapper = new ObjectMapper();

    @Test
    void queryForContext_noSources_returnsEmptyString() {
        var client = new RagClient(stubProperties(List.of()), mapper);
        var context = client.queryForContext("what is kubernetes");
        assertEquals("", context);
    }

    @Test
    void query_noSources_returnsEmptyList() {
        var client = new RagClient(stubProperties(List.of()), mapper);
        var results = client.query("anything");
        assertTrue(results.isEmpty());
    }

    @Test
    void query_sourceWithZeroTopK_skipped() {
        // A source with topK=0 should be skipped entirely
        var source = stubRagSource("disabled-source", "http://localhost:9999", 0);
        var client = new RagClient(stubProperties(List.of(source)), mapper);
        var results = client.query("test query");
        assertTrue(results.isEmpty());
    }

    @Test
    void query_sourceWithNegativeTopK_skipped() {
        var source = stubRagSource("neg-source", "http://localhost:9999", -1);
        var client = new RagClient(stubProperties(List.of(source)), mapper);
        var results = client.query("test query");
        assertTrue(results.isEmpty());
    }

    @Test
    void query_unreachableEndpoint_returnsEmptyGracefully() {
        // RagClient catches exceptions in querySource and returns empty list
        var source = stubRagSource("unreachable", "http://192.0.2.1:1", 5);
        var client = new RagClient(stubProperties(List.of(source)), mapper);
        var results = client.query("test query");
        assertTrue(results.isEmpty());
    }

    @Test
    void queryForContext_unreachableEndpoint_returnsEmptyString() {
        var source = stubRagSource("unreachable", "http://192.0.2.1:1", 5);
        var client = new RagClient(stubProperties(List.of(source)), mapper);
        var context = client.queryForContext("test query");
        assertEquals("", context);
    }

    @Test
    void healthCheck_noSources_returnsEmptyMap() {
        var client = new RagClient(stubProperties(List.of()), mapper);
        var health = client.healthCheck();
        assertTrue(health.isEmpty());
    }

    @Test
    void healthCheck_unreachableSource_returnsFalse() {
        var source = stubRagSource("dead-source", "http://192.0.2.1:1", 5);
        var client = new RagClient(stubProperties(List.of(source)), mapper);
        var health = client.healthCheck();
        assertEquals(1, health.size());
        assertFalse(health.get("dead-source"));
    }

    @Test
    void ragResult_record_fieldsAccessible() {
        var result = new RagClient.RagResult("source-1", "some content", 0.95, Map.of("key", "val"));
        assertEquals("source-1", result.source());
        assertEquals("some content", result.content());
        assertEquals(0.95, result.score(), 0.001);
        assertEquals("val", result.metadata().get("key"));
    }

    @Test
    void multipleSources_allQueriedIndependently() {
        // Both sources are unreachable, but the client should attempt both
        var source1 = stubRagSource("source-a", "http://192.0.2.1:1", 3);
        var source2 = stubRagSource("source-b", "http://192.0.2.2:1", 5);
        var client = new RagClient(stubProperties(List.of(source1, source2)), mapper);
        var results = client.query("multi-source test");
        // Both should fail gracefully and return empty
        assertTrue(results.isEmpty());
    }

    @Test
    void healthCheck_multipleSources_allChecked() {
        var source1 = stubRagSource("src-1", "http://192.0.2.1:1", 3);
        var source2 = stubRagSource("src-2", "http://192.0.2.2:1", 5);
        var client = new RagClient(stubProperties(List.of(source1, source2)), mapper);
        var health = client.healthCheck();
        assertEquals(2, health.size());
        assertFalse(health.get("src-1"));
        assertFalse(health.get("src-2"));
    }

    // --- Stub helpers ---

    private static AgentProperties.RagSource stubRagSource(String name, String endpoint, int topK) {
        return new AgentProperties.RagSource() {
            @Override public String name() { return name; }
            @Override public String endpoint() { return endpoint; }
            @Override public int topK() { return topK; }
            @Override public Optional<Double> threshold() { return Optional.empty(); }
            @Override public Optional<String> mcpEndpoint() { return Optional.empty(); }
            @Override public Optional<String> tool() { return Optional.empty(); }
        };
    }

    private static AgentProperties stubProperties(List<AgentProperties.RagSource> sources) {
        return new AgentProperties() {
            @Override public ai.kubemoot.agent.config.AgentProperties.Scheduler scheduler() { return ai.kubemoot.agent.TestStubs.scheduler(); }
            @Override public Memory memory() { return ai.kubemoot.agent.TestStubs.memory(); }
            @Override public String agentName() { return "test-agent"; }
            @Override public String agentDescription() { return ""; }
            @Override public Optional<String> work() { return Optional.empty(); }
            @Override public String agentType() { return "chat"; }
            @Override public Optional<String> systemPrompt() { return Optional.empty(); }
            @Override public Optional<String> systemPromptFile() { return Optional.empty(); }
            @Override public Model model() { return new Model() {
                @Override public String name() { return "default"; }
                @Override public String server() { return "ollama"; }
                @Override public String model() { return "qwen2.5:32b"; }
                @Override public String endpoint() { return "http://localhost:11434"; }
                @Override public Optional<Double> temperature() { return Optional.of(0.3); }
                @Override public int maxTokens() { return 4096; }
                @Override public int maxToolIterations() { return 10; }
                @Override public Optional<Boolean> think() { return Optional.empty(); }
            }; }
            @Override public Gateway gateway() { return new Gateway() {
                @Override public boolean enabled() { return false; }
                @Override public Optional<String> endpoint() { return Optional.empty(); }
                @Override public Optional<String> tokenFile() { return Optional.empty(); }
                @Override public Optional<String> peerTokenFile() { return Optional.empty(); }
                @Override public String healthCheckInterval() { return "30s"; }
                @Override public String healthCheckTimeout() { return "5s"; }
                @Override public boolean requiredForReadiness() { return true; }
            }; }
            @Override public Nats nats() { return new Nats() {
                @Override public Optional<String> url() { return Optional.empty(); }
            }; }
            @Override public Discuss discuss() { return new Discuss() {
                @Override public Optional<String> channels() { return Optional.empty(); }
                @Override public int timeoutSeconds() { return 30; }
                @Override public int maxInferencesPerMinute() { return 10; }
                @Override public int maxContributionsPerThread() { return 3; }
                @Override public boolean tooler() { return true; }
                @Override public Optional<String> keywords() { return Optional.empty(); }
                @Override public String relevanceMode() { return "keyword"; }
                @Override public Optional<String> relevancePromptHint() { return Optional.empty(); }
                @Override public String priority() { return "medium"; }
                @Override public int advisoryGraceSeconds() { return 5; }
                @Override public String role() { return "tooler"; }
                @Override public boolean coordinator() { return false; }
                @Override public Optional<String> alwaysCandidateAgents() { return Optional.empty(); }
                @Override public boolean answerDirectly() { return true; }
                @Override public boolean hasAnalysts() { return false; }
                @Override public Optional<String> reviewConvene() { return Optional.empty(); }
                @Override public Optional<String> reviewFallback() { return Optional.empty(); }
                @Override public Optional<String> reviewGeneralists() { return Optional.empty(); }
                @Override public Optional<String> reviewOrder() { return Optional.empty(); }
                @Override public Optional<String> reviewWhen() { return Optional.empty(); }
                @Override public Optional<String> recruitWhen() { return Optional.empty(); }
                @Override public Optional<String> recruitScope() { return Optional.empty(); }
                @Override public Optional<String> recruitSignal() { return Optional.empty(); }
                @Override public Optional<Integer> recruitMaxPerDiscussion() { return Optional.empty(); }
                @Override public Optional<String> ratifyEnabled() { return Optional.empty(); }
                @Override public Optional<Integer> ratifyMaxRounds() { return Optional.empty(); }
                @Override public Optional<String> ratifyRoster() { return Optional.empty(); }
                @Override public Optional<String> signals() { return Optional.empty(); }
                @Override public Optional<Integer> recheckMaxRounds() { return Optional.empty(); }
                @Override public int advisoryTimeoutSeconds() { return 10; }
                @Override public int evaluationTimeoutSeconds() { return 300; }
                @Override public int reviewTimeoutSeconds() { return 15; }
                @Override public int minEvalSeconds() { return 45; }
                @Override public int settleSeconds() { return 5; }
                @Override public int minReviewSeconds() { return 10; }
                @Override public int synthesisTimeoutSeconds() { return 90; }
                @Override public Optional<String> triagePrompt() { return Optional.empty(); }
                @Override public Optional<String> jetstreamConsumer() { return Optional.empty(); }
                @Override public int evalGraceSeconds() { return 10; }
                @Override public int conversationMaxTurns() { return 10; }
                @Override public int conversationTtlMinutes() { return 1440; }
                @Override public int resumePreFilterTopK() { return 5; }
            }; }
            @Override public Onboarding onboarding() { return new Onboarding() { @Override public boolean enabled() { return false; }
                @Override public boolean mode() { return false; }
                @Override public int gapDetectionTimeoutSeconds() { return 10; }
            }; }
            @Override public Rtfm rtfm() { return new Rtfm() {
                @Override public boolean mode() { return false; }
            }; }
            @Override public Heartbeat heartbeat() { return new Heartbeat() {
                @Override public boolean enabled() { return true; }
                @Override public int intervalSeconds() { return 60; }
            }; }
            @Override public Optional<List<RagSource>> ragSources() {
                return sources.isEmpty() ? Optional.empty() : Optional.of(sources);
            }
            @Override public Optional<List<McpServer>> mcpServers() { return Optional.empty(); }
            @Override public Optional<List<String>> enabledTools() { return Optional.empty(); }
            @Override public Optional<List<String>> disabledTools() { return Optional.empty(); }
            @Override public TriageModel triageModel() { return new TriageModel() {
                @Override public Optional<String> modelId() { return Optional.empty(); }
                @Override public Optional<String> endpoint() { return Optional.empty(); }
                @Override public Optional<Double> temperature() { return Optional.of(0.3); }
                @Override public int maxTokens() { return 2048; }
                @Override public int timeoutSeconds() { return 120; }
            }; }
            @Override public Optional<String> namespace() { return Optional.of("ns-test"); }
            @Override public Optional<String> crew() { return Optional.empty(); }
            @Override public Optional<String> crewVersion() { return Optional.empty(); }
            @Override public Optional<String> defaultTimeZone() { return Optional.empty(); }
            @Override public boolean exposeCaller() { return false; }
            @Override public ResumeSearch resumeSearch() { return new ResumeSearch() {
                @Override public Optional<String> endpoint() { return Optional.empty(); }
            }; }
        };
    }

    @Test
    void queryGetsResultsFromAServiceThatRejectsHttp2Upgrades() throws Exception {
        try (var stub = new McpStubServer("docs_search")) {
            var source = stubRagSource("docs", stub.endpoint(), 3);
            var results = new RagClient(stubProperties(List.of(source)), mapper).query("What does Degraded mean?");
            assertEquals(1, results.size());
            assertTrue(results.get(0).content().contains("Degraded means"));
        }
    }

    @Test
    void anErrorStatusYieldsNoResults() throws Exception {
        try (var stub = new McpStubServer("docs_search")) {
            stub.httpStatus = 500;
            var source = stubRagSource("docs", stub.endpoint(), 3);
            assertTrue(new RagClient(stubProperties(List.of(source)), mapper).query("q").isEmpty());
        }
    }

    @Test
    void theSourceIsSearchedThroughItsContractToolWithTheQuestionAndTopK() throws Exception {
        try (var stub = new McpStubServer("docs_search")) {
            var client = new RagClient(stubProperties(List.of(stubRagSource("docs", stub.endpoint(), 3))), mapper);
            client.query("What does Degraded mean?");
            assertEquals(1, stub.calls.size());
            assertEquals("What does Degraded mean?", stub.calls.get(0).path("query").asText());
            assertEquals(3, stub.calls.get(0).path("top_k").asInt());
        }
    }

    @Test
    void aDeclaredToolAndEndpointAreUsedInsteadOfTheDefaults() throws Exception {
        try (var stub = new McpStubServer("custom_tool")) {
            var source = new AgentProperties.RagSource() {
                @Override public String name() { return "docs"; }
                @Override public String endpoint() { return "http://127.0.0.1:1"; }
                @Override public int topK() { return 2; }
                @Override public Optional<Double> threshold() { return Optional.empty(); }
                @Override public Optional<String> mcpEndpoint() { return Optional.of(stub.endpoint() + "/mcp"); }
                @Override public Optional<String> tool() { return Optional.of("custom_tool"); }
            };
            assertEquals(1, new RagClient(stubProperties(List.of(source)), mapper).query("q").size());
            assertEquals("custom_tool", RagClient.toolName(source));
        }
    }

    @Test
    void anAnswerWithoutStructuredPassagesIsNotAnAnswer() throws Exception {
        try (var stub = new McpStubServer("docs_search")) {
            stub.structured = null;
            var client = new RagClient(stubProperties(List.of(stubRagSource("docs", stub.endpoint(), 3))), mapper);
            assertEquals("", client.queryForContext("q"), "an engine that breaks the contract adds nothing to the prompt");
            stub.structured = "{\"results\":[]}";
            assertTrue(client.query("q").isEmpty());
        }
    }

    @Test
    void aToolErrorYieldsNoResults() throws Exception {
        try (var stub = new McpStubServer("docs_search")) {
            stub.toolError = true;
            assertTrue(new RagClient(stubProperties(List.of(stubRagSource("docs", stub.endpoint(), 3))), mapper).query("q").isEmpty());
        }
    }

    @Test
    void thePassageCarriesItsPathAndScoreIntoTheContext() throws Exception {
        try (var stub = new McpStubServer("docs_search")) {
            var context = new RagClient(stubProperties(List.of(stubRagSource("docs", stub.endpoint(), 3))), mapper)
                    .queryForContext("q");
            assertTrue(context.contains("### From: docs"));
            assertTrue(context.contains("Document: docs/status.md"));
            assertTrue(context.contains("Degraded means the coordinator cannot be scheduled."));
        }
    }

    @Test
    void aSourceIsHealthyWhenItListsItsSearchTool() throws Exception {
        try (var stub = new McpStubServer("docs_search")) {
            var client = new RagClient(stubProperties(List.of(stubRagSource("docs", stub.endpoint(), 3))), mapper);
            assertTrue(client.healthCheck().get("docs"));
            stub.tools = List.of("other_search");
            assertFalse(client.healthCheck().get("docs"), "a server without the source's tool is not healthy");
        }
    }

    @Test
    void aSourceServedUnderAPathIsAskedAtThatPath() throws Exception {
        try (var stub = new McpStubServer("docs_search", "/sources/docs/mcp")) {
            var byBase = stubRagSource("docs", stub.endpoint() + "/sources/docs", 3);
            assertEquals(1, new RagClient(stubProperties(List.of(byBase)), mapper).query("q").size(),
                    "the endpoint plus /mcp is asked at its own path, not at the server's /mcp");
            var explicit = new AgentProperties.RagSource() {
                @Override public String name() { return "docs"; }
                @Override public String endpoint() { return "http://127.0.0.1:1"; }
                @Override public int topK() { return 3; }
                @Override public Optional<Double> threshold() { return Optional.empty(); }
                @Override public Optional<String> mcpEndpoint() { return Optional.of(stub.endpoint() + "/sources/docs/mcp"); }
                @Override public Optional<String> tool() { return Optional.empty(); }
            };
            assertEquals(1, new RagClient(stubProperties(List.of(explicit)), mapper).query("q").size(),
                    "the operator's MCP endpoint is asked at its own path");
        }
    }

    @Test
    void anEndpointSplitsIntoItsOriginAndItsPath() {
        assertEquals(new RagClient.EndpointParts("http://pilot-query.pilot:8000", "/sources/kubectl-reference/mcp"),
                RagClient.endpointParts("http://pilot-query.pilot:8000/sources/kubectl-reference/mcp"));
        assertEquals(new RagClient.EndpointParts("https://u@h", "/"), RagClient.endpointParts("https://u@h"));
        assertEquals(new RagClient.EndpointParts("http://h:1", "/mcp?tenant=a%20b"), RagClient.endpointParts("http://h:1/mcp?tenant=a%20b"));
        assertEquals(new RagClient.EndpointParts("http://[::1]:8000", "/x/mcp/"), RagClient.endpointParts("http://[::1]:8000/x/mcp/"));
        assertEquals(new RagClient.EndpointParts("http://u@h:2", "/s/mcp"), RagClient.endpointParts("http://u@h:2/s/mcp"));
        assertThrows(IllegalArgumentException.class, () -> RagClient.endpointParts("query:8000/mcp"));
        assertThrows(IllegalArgumentException.class, () -> RagClient.endpointParts("/sources/docs/mcp"));
    }

    @Test
    void aFailureIsLoggedByItsStatusNeverByTheBodyTheTransportQuotes() {
        var quoting = new RuntimeException("Client failed to initialize",
                new RuntimeException("Received unexpected status code: 502, response body: why does ACME-7731 fail"));
        assertEquals("RuntimeException: Client failed to initialize <- RuntimeException: Received unexpected status code: 502",
                RagClient.failureLine(quoting));
        assertFalse(RagClient.failureLine(quoting).contains("ACME"));
        assertFalse(RagClient.failureLine(new IllegalStateException("bad answer; body: ACME-7731")).contains("ACME"));
        assertTrue(RagClient.failureLine(new IllegalStateException("nobody: listening")).contains("nobody: listening"));
    }

    @Test
    void aFailureIsLoggedAsItsWholeCauseChainOnOneLine() {
        var failure = new RuntimeException("Failed to send message",
                new IllegalStateException("Cannot construct instance\nof type X", new java.net.ConnectException()));
        assertEquals("RuntimeException: Failed to send message <- IllegalStateException: Cannot construct instance of type X"
                + " <- ConnectException", RagClient.failureLine(failure));
    }

    @Test
    void aJsonFailureIsLoggedWithoutTheTextItCouldNotParse() {
        var json = new com.fasterxml.jackson.core.JsonParseException(null, "Unexpected character");
        var line = RagClient.failureLine(new RuntimeException("Failed to read answer", json));
        assertTrue(line.endsWith("JsonParseException: Unexpected character"), line);
        var token = new com.fasterxml.jackson.core.JsonParseException(null, "Unrecognized token 'ACME-7731': was expecting JSON");
        var quoted = RagClient.failureLine(new RuntimeException("For input string: \"ACME-7731\"", token));
        assertFalse(quoted.contains("ACME"), quoted);
        assertTrue(quoted.contains("Unrecognized token '...': was expecting JSON"), quoted);
    }

    @Test
    void aLongMessageIsCutAndALoopingChainEnds() {
        var loop = new LoopingException();
        var line = RagClient.failureLine(new RuntimeException("x".repeat(500), loop));
        assertTrue(line.startsWith("RuntimeException: " + "x".repeat(160) + "..."), line);
        assertTrue(line.split(" <- ").length <= 8, line);
        assertEquals("RuntimeException", RagClient.failureLine(new RuntimeException((String) null)));
    }

    /** A cause chain that names itself through a second exception, as a careless library can build. */
    private static final class LoopingException extends RuntimeException {
        private final RuntimeException partner = new RuntimeException("partner");

        @Override
        public synchronized Throwable getCause() {
            return partner.getCause() == null ? partner.initCause(this) : partner;
        }
    }

    @Test
    void aConnectionThatFailedIsMadeAgainOnTheNextQuestion() throws Exception {
        try (var stub = new McpStubServer("docs_search")) {
            var client = new RagClient(stubProperties(List.of(stubRagSource("docs", stub.endpoint(), 3))), mapper);
            assertEquals(1, client.query("q").size());
            stub.httpStatus = 503;
            assertTrue(client.query("q").isEmpty());
            stub.httpStatus = 0;
            assertEquals(1, client.query("q").size(), "the next question reconnects");
        }
    }

}
