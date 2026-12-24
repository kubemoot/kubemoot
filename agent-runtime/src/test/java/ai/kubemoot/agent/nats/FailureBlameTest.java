package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.nats.FailureBlame.Blame;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.params.ParameterizedTest;
import org.junit.jupiter.params.provider.CsvSource;
import org.junit.jupiter.params.provider.MethodSource;
import org.junit.jupiter.params.provider.ValueSource;

import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.stream.Stream;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

/** Whose failure a failure signal is: the agent's own only on proof that a working backend refused. */
class FailureBlameTest {

    private static final String PROMETHEUS_400 =
            "{\"error\": \"Prometheus returned HTTP 400 Bad Request: parse error: unexpected identifier\"}";
    private static final String NODE_404 = "{\"error\": \"nodes \\\"gpu-9\\\" not found (404 Not Found)\"}";
    private static final String CONNECTION_REFUSED = "{\"error\": \"Connection refused\"}";
    private static final String SAME_TOOL = "same_tool_repeated";
    private static final String TOO_MANY = "too_many_tool_failures";
    private static final String GATHER_FAILED = "gather_failed";
    private static final String ITERATIONS = "iterations_exhausted";
    private static final String NO_DATA = "NO_DATA";
    private static final String PARAPHRASE = "the tool returned an error";

    private static String lower(String s) {
        return s.toLowerCase(Locale.ROOT);
    }

    @Test
    void aReplyCutBeforeAnAnswerIsTheAgentsOwn() {
        assertEquals(FailureBlame.Blame.AGENT, FailureBlame.of("reply_cut", "", "the reply reached its limit of 2048 tokens"));
    }

    @ParameterizedTest
    @ValueSource(strings = {"tools_unavailable", "loop_time_exceeded", "context_exceeded", "model_timeout",
            "model_oom", "internal_exception", "server_unreachable", "operator_unreachable", "model_not_ready",
            "no_model_available", "budget_exhausted", "no_verdict", "", "unheard_of"})
    void everyOtherFailureType_isInfrastructure_whateverTheTextSays(String type) {
        assertEquals(Blame.INFRASTRUCTURE, FailureBlame.of(type, PROMETHEUS_400, "no data"));
    }

    @Test
    void aMissingFailureType_isInfrastructure() {
        assertEquals(Blame.INFRASTRUCTURE, FailureBlame.of(null, null, null));
    }

    @ParameterizedTest
    @ValueSource(strings = {SAME_TOOL, TOO_MANY, GATHER_FAILED, ITERATIONS, "GATHER_FAILED"})
    void everyToolResultFailureType_isTheAgentsOwnOnlyOnProofTheBackendRefused(String type) {
        assertEquals(Blame.AGENT, FailureBlame.of(type, PROMETHEUS_400, ""));
        assertEquals(Blame.AGENT, FailureBlame.of(type, NODE_404, ""));
        assertEquals(Blame.AGENT, FailureBlame.of(type, "{\"error\": \"invalid arguments: metric is required\"}", ""));
        assertEquals(Blame.AGENT, FailureBlame.of(type, "", NO_DATA + ": the query failed with HTTP 422"));
    }

    @ParameterizedTest
    @ValueSource(strings = {SAME_TOOL, TOO_MANY, GATHER_FAILED, ITERATIONS})
    void withoutProof_aToolResultFailureIsInfrastructure(String type) {
        assertEquals(Blame.INFRASTRUCTURE, FailureBlame.of(type, null, null));
        assertEquals(Blame.INFRASTRUCTURE, FailureBlame.of(type, "", ""));
        assertEquals(Blame.INFRASTRUCTURE, FailureBlame.of(type, "{\"error\": \"boom\"}", ""));
        assertEquals(Blame.INFRASTRUCTURE, FailureBlame.of(type, null, PARAPHRASE));
        assertEquals(Blame.INFRASTRUCTURE, FailureBlame.of(type, PARAPHRASE, NO_DATA));
    }

    @ParameterizedTest
    @ValueSource(strings = {GATHER_FAILED, ITERATIONS})
    void aGatherFailure_whoseErrorShowsABrokenBackend_isInfrastructure(String type) {
        assertEquals(Blame.INFRASTRUCTURE, FailureBlame.of(type, CONNECTION_REFUSED, ""));
        assertEquals(Blame.INFRASTRUCTURE, FailureBlame.of(type, null, "HTTP 503 Service Unavailable"));
    }

    @Test
    void noUsableData_isTheAgentsOwn_whateverItsWordsDoNotSay() {
        String type = SignalVerdicts.NO_USABLE_DATA;
        assertEquals(Blame.AGENT, FailureBlame.of(type, null, null));
        assertEquals(Blame.AGENT, FailureBlame.of(type, "", "No data: " + PARAPHRASE));
        assertEquals(Blame.AGENT, FailureBlame.of(type, "resources_list: unknown resource", "No data: only charts are listed"));
        assertEquals(Blame.AGENT, FailureBlame.of(type, "", "No data: 14 releases, chart kubemoot-operator@0.359.0-rc.532"),
                "a number in the agent's report is no HTTP status");
    }

    @Test
    void noUsableData_neverHidesAnOutage() {
        String type = SignalVerdicts.NO_USABLE_DATA;
        assertEquals(Blame.INFRASTRUCTURE, FailureBlame.of(type, CONNECTION_REFUSED, "No data: one list is missing"));
        assertEquals(Blame.INFRASTRUCTURE, FailureBlame.of(type, "query: HTTP 503", ""));
        assertEquals(Blame.INFRASTRUCTURE, FailureBlame.of(type, "", "No data: curl said connection refused"),
                "a program can print an outage in a call that succeeded");
        assertEquals(Blame.INFRASTRUCTURE, FailureBlame.of(type, "", "No data: the API returned HTTP 503"));
        assertEquals(Blame.INFRASTRUCTURE, FailureBlame.of(type, "", "No data: status code 401 from the API"));
    }

    @Test
    void aBrokenBackendWinsOverARefusalInTheSameText() {
        assertEquals(Blame.INFRASTRUCTURE, FailureBlame.of(SAME_TOOL,
                "{\"error\": \"HTTP 400 Bad Request after Connection refused retry\"}", ""));
    }

    static Stream<String> brokenBackendErrors() {
        return Stream.of("dial tcp: lookup prometheus on 10.96.0.10:53: no such host",
            "Get \"http://prometheus:9090/api/v1/query\": context deadline exceeded",
            "Get \"http://prometheus:9090/api/v1/query\": dial tcp 10.0.0.5:9090: connect: connection refused",
            "404 page not found",
            "java.net.ConnectException: Connection refused",
            "javax.net.ssl.SSLHandshakeException: PKIX path building failed",
            "x509: certificate signed by unknown authority",
            "remote error: tls: handshake failure",
            "unexpected EOF",
            "{\"jsonrpc\":\"2.0\",\"error\":{\"code\":-32601,\"message\":\"Method not found\"}}",
            "MCP error: tool not found: query_range",
            "HTTP 401 invalid_token",
            "Invalid API key provided",
            "requests.exceptions.HTTPError: 503 Server Error: Service Unavailable for url: http://x/q",
            "HTTP 500 Internal Server Error",
            "HTTP 502 Bad Gateway",
            "Read timed out",
            "MCP transport error: stream closed",
            "HTTP 403 Forbidden",
            "HTTP 429 Too Many Requests",
            "route not found: /v1/query",
            "endpoint not found",
            "unsupported protocol scheme \"\"",
            "tool \"x\" not found", "method \"x\" not found", "server \"x\" not found",
            "service \"x\" not found", "route \"x\" not found", "endpoint \"x\" not found",
            "page \"x\" not found", "{\"error\": \"tool \\\"query\\\" not found\"}",
            "upstream connect error: no healthy upstream", "Connection aborted.", "Error: ECONNREFUSED 127.0.0.1:9090",
            "getaddrinfo ENOTFOUND prometheus", "503 service temporarily unavailable", "stream closed before the response", "dial tcp 10.0.0.5:9090: i/o error",
            "404 Not Found", "HTTP 404", "status 404", "code: 404");
    }

    /** Real error strings of backends that are broken or misrouted: infrastructure, never the agent's own. */
    @ParameterizedTest
    @MethodSource("brokenBackendErrors")
    void realBrokenBackendErrors_areInfrastructureForEveryToolResultType(String error) {
        for (String type : List.of(SAME_TOOL, TOO_MANY, GATHER_FAILED, ITERATIONS)) {
            assertEquals(Blame.INFRASTRUCTURE, FailureBlame.of(type, error, ""), type + ": " + error);
        }
    }

    static Stream<String> backendRefusals() {
        return Stream.of("requests.exceptions.HTTPError: 400 Client Error: Bad Request for url: http://prom:9090/api/v1/query?query=x",
            "{\"status\":\"error\",\"errorType\":\"bad_data\",\"error\":\"invalid parameter \\\"query\\\"\"}",
            "parse error: unexpected character in promql",
            "Error from server (NotFound): nodes \"rig1\" not found",
            "nodes \"rig1\" not found",
            "pods \"web-0\" not found",
            "deployments.apps \"web\" not found",
            "helmreleases.helm.toolkit.fluxcd.io \"kubemoot\" not found",
            "unknown metric: gpu_foo_bar",
            "error: ResourceNotFound: no such release",
            "NamespaceNotFound",
            "status 422",
            "HTTP/1.1 400",
            "invalid argument: namespace is required",
            "invalid query");
    }

    /** Real refusals from a working backend: the agent's own failure. */
    @ParameterizedTest
    @MethodSource("backendRefusals")
    void realRefusals_areTheAgentsOwn(String error) {
        assertEquals(Blame.AGENT, FailureBlame.of(SAME_TOOL, error, ""), error);
        assertEquals(Blame.AGENT, FailureBlame.of(GATHER_FAILED, error, ""), error);
    }

    /** A very long error that nearly matches the resource-not-found wording is judged at once, with no stack growth. */
    @Test
    void aVeryLongNearMatchIsJudgedQuickly() {
        String[] inputs = {
                "a".repeat(200_000),
                "nodes" + ".a-b".repeat(50_000) + " \"rig1\" nope",
                "pods \"" + "a.".repeat(100_000),
                "x".repeat(100_000) + " \"rig1\" not found" };
        for (String input : inputs) {
            org.junit.jupiter.api.Assertions.assertTimeoutPreemptively(java.time.Duration.ofSeconds(30),
                    () -> FailureBlame.of(SAME_TOOL, input, ""));
        }
        assertEquals(Blame.AGENT, FailureBlame.of(SAME_TOOL, "nodes" + ".a-b".repeat(5_000) + " \"rig1\" not found", ""));
        assertEquals(Blame.INFRASTRUCTURE, FailureBlame.of(SAME_TOOL, "s \"rig1\" not found", ""));
    }

    /** A number is not an HTTP status unless it sits in HTTP context. */
    @ParameterizedTest
    @ValueSource(strings = {"GET /api/404", "dial 10.0.0.5:400", "trace 404", "id 410", "http://host:4040/q",
            "no such file", "unsupported media", "invalid", "not found", "does not exist", "port 4000 or 5432"})
    void aBareNumberOrVagueWord_isNoRefusalProof(String text) {
        assertFalse(FailureBlame.showsRefusal(lower(text)), text);
        assertEquals(Blame.INFRASTRUCTURE, FailureBlame.of(SAME_TOOL, text, ""), text);
    }

    @Test
    void theLastErrorIsPreferredToTheSignalText() {
        assertEquals(Blame.AGENT, FailureBlame.of(SAME_TOOL, PROMETHEUS_400, "timed out"));
        assertEquals(Blame.INFRASTRUCTURE, FailureBlame.of(SAME_TOOL, "  ", "HTTP 500"));
    }

    @CsvSource({"thereof,false", "an eof here,true", "tls handshake,true", "settlsx,false"})
    @ParameterizedTest
    void shortInfrastructureWordsNeedAWordBoundary(String text, boolean expected) {
        assertEquals(expected, FailureBlame.showsBrokenBackend(text));
    }

    @Test
    void split_putsEachFailedAgentWithItsOwnCause() {
        var signals = Map.of("gpu", NO_DATA, "nodes", "Tool 'get' failed 2 times", "disk", "Connection refused",
                "old", "restarted");
        var types = Map.of("gpu", GATHER_FAILED, "nodes", SAME_TOOL, "disk", SAME_TOOL);
        var errors = Map.of("gpu", PROMETHEUS_400, "nodes", NODE_404, "disk", CONNECTION_REFUSED);

        var split = FailureBlame.split(signals, types, errors);

        assertEquals(List.of("gpu", "nodes"), List.copyOf(split.agent()));
        assertEquals(List.of("disk", "old"), List.copyOf(split.infrastructure()));
    }

    @Test
    void split_afterARestart_wheneverTheFailureMapsAreEmpty_isAllInfrastructure() {
        var split = FailureBlame.split(Map.of("gpu", NO_DATA, "nodes", "failed"), Map.of(), Map.of());

        assertTrue(split.agent().isEmpty());
        assertEquals(List.of("gpu", "nodes"), List.copyOf(split.infrastructure()));
    }

    @Test
    void split_ofNoFailures_isEmpty() {
        var split = FailureBlame.split(Map.of(), Map.of(), Map.of());
        assertTrue(split.agent().isEmpty() && split.infrastructure().isEmpty());
    }
}
