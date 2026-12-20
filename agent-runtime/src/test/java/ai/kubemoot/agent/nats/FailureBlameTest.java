package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.nats.FailureBlame.Blame;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.params.ParameterizedTest;
import org.junit.jupiter.params.provider.CsvSource;
import org.junit.jupiter.params.provider.ValueSource;

import java.util.Map;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;

/** Whose failure a failure signal is: the agent's own or the infrastructure's. */
class FailureBlameTest {

    private static final String PROMETHEUS_400 =
            "{\"error\": \"Prometheus returned HTTP 400 Bad Request: parse error: unexpected identifier\"}";
    private static final String NODE_404 = "{\"error\": \"nodes \\\"gpu-9\\\" not found (404 Not Found)\"}";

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
    @ValueSource(strings = {"gather_failed", "iterations_exhausted", "GATHER_FAILED"})
    void aGatherOrTurnsFailure_isTheAgentsOwnWithoutAnyErrorText(String type) {
        assertEquals(Blame.AGENT, FailureBlame.of(type, null, null));
        assertEquals(Blame.AGENT, FailureBlame.of(type, "", "NO_DATA: the query was refused"));
    }

    @ParameterizedTest
    @ValueSource(strings = {"gather_failed", "iterations_exhausted"})
    void aGatherFailure_whoseErrorShowsABrokenBackend_isInfrastructure(String type) {
        assertEquals(Blame.INFRASTRUCTURE, FailureBlame.of(type, "{\"error\": \"Connection refused\"}", ""));
        assertEquals(Blame.INFRASTRUCTURE, FailureBlame.of(type, null, "HTTP 503 Service Unavailable"));
    }

    @ParameterizedTest
    @ValueSource(strings = {"same_tool_repeated", "too_many_tool_failures"})
    void aRepeatedToolFailure_isTheAgentsOwnWhenTheBackendAnsweredAndRefused(String type) {
        assertEquals(Blame.AGENT, FailureBlame.of(type, PROMETHEUS_400, ""));
        assertEquals(Blame.AGENT, FailureBlame.of(type, NODE_404, ""));
        assertEquals(Blame.AGENT, FailureBlame.of(type, "{\"error\": \"invalid arguments: metric is required\"}", ""));
        assertEquals(Blame.AGENT, FailureBlame.of(type, "", "Tool 'query' failed 2 times; last error: HTTP 422"));
    }

    @ParameterizedTest
    @CsvSource(delimiter = '|', value = {
            "{\"error\": \"Connection refused: prometheus:9090\"}",
            "{\"error\": \"java.net.ConnectException: failed to connect\"}",
            "{\"error\": \"Read timed out\"}",
            "{\"error\": \"HTTP 500 Internal Server Error\"}",
            "{\"error\": \"HTTP 503\"}",
            "{\"error\": \"HTTP 502 Bad Gateway\"}",
            "{\"error\": \"MCP transport error: stream closed\"}",
            "{\"error\": \"HTTP 401 Unauthorized\"}",
            "{\"error\": \"HTTP 403 Forbidden\"}",
            "{\"error\": \"HTTP 429 Too Many Requests\"}"})
    void aRepeatedToolFailure_isInfrastructureWhenTheToolOrItsBackendIsBroken(String error) {
        assertEquals(Blame.INFRASTRUCTURE, FailureBlame.of("same_tool_repeated", error, ""));
        assertEquals(Blame.INFRASTRUCTURE, FailureBlame.of("too_many_tool_failures", error, ""));
    }

    @Test
    void aBrokenBackendWinsOverARefusalInTheSameText() {
        assertEquals(Blame.INFRASTRUCTURE, FailureBlame.of("same_tool_repeated",
                "{\"error\": \"HTTP 400 Bad Request after Connection refused retry\"}", ""));
    }

    @Test
    void aRepeatedToolFailure_withMissingOrUnreadableEvidence_isInfrastructure() {
        assertEquals(Blame.INFRASTRUCTURE, FailureBlame.of("same_tool_repeated", null, null));
        assertEquals(Blame.INFRASTRUCTURE, FailureBlame.of("same_tool_repeated", "", ""));
        assertEquals(Blame.INFRASTRUCTURE, FailureBlame.of("same_tool_repeated", "{\"error\": \"boom\"}", ""));
    }

    @Test
    void theLastErrorIsPreferredToTheSignalText() {
        assertEquals(Blame.AGENT, FailureBlame.of("same_tool_repeated", PROMETHEUS_400, "timed out"));
        assertEquals(Blame.INFRASTRUCTURE, FailureBlame.of("same_tool_repeated", "  ", "HTTP 500"));
    }

    @Test
    void aPortNumberIsNotAStatus() {
        assertEquals(Blame.INFRASTRUCTURE,
                FailureBlame.of("same_tool_repeated", "{\"error\": \"could not use port 4000 or 5432\"}", ""));
    }

    @Test
    void split_putsEachFailedAgentWithItsOwnCause() {
        var signals = Map.of("gpu", "NO_DATA", "nodes", "Tool 'get' failed 2 times", "disk", "Connection refused",
                "old", "restarted");
        var types = Map.of("gpu", "gather_failed", "nodes", "same_tool_repeated", "disk", "same_tool_repeated");
        var errors = Map.of("nodes", NODE_404, "disk", "{\"error\": \"Connection refused\"}");

        var split = FailureBlame.split(signals, types, errors);

        assertEquals(java.util.List.of("gpu", "nodes"), java.util.List.copyOf(split.agent()));
        assertEquals(java.util.List.of("disk", "old"), java.util.List.copyOf(split.infrastructure()));
    }

    @Test
    void split_ofNoFailures_isEmpty() {
        var split = FailureBlame.split(Map.of(), Map.of(), Map.of());
        assertTrue(split.agent().isEmpty() && split.infrastructure().isEmpty());
    }
}
