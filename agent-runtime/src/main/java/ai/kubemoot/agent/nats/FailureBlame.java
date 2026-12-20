package ai.kubemoot.agent.nats;

import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Set;
import java.util.TreeSet;
import java.util.regex.Pattern;

/**
 * Whose failure a failure signal is. A failure is the agent's own only on positive proof that a
 * working backend answered and refused the request (a refused query, a missing resource): a
 * refusal marker in the last tool error or the signal text, and no sign of a broken backend.
 * Everything else is infrastructure: no evidence, a paraphrase such as "the tool returned an
 * error", ambiguous text, or any failureType that is not about tool results (a model server, the
 * gateway, a time or context limit). The cause is read from what the signal already carries: its
 * failureType, then the last tool error text. No outage is ever hidden as an agent's own failure.
 */
final class FailureBlame {

    enum Blame { INFRASTRUCTURE, AGENT }

    /** failureType values (ToolCallFailure.FailureType names, lower case) judged by the error text. */
    private static final Set<String> JUDGED_BY_TEXT = Set.of(
            "same_tool_repeated", "too_many_tool_failures", "gather_failed", "iterations_exhausted");

    /** The tool, its backend or the network could not be reached or failed on its side; checked first. */
    private static final List<String> INFRASTRUCTURE_PHRASES = List.of(
            "connection refused", "connectexception", "connection reset", "connection closed",
            "connect timed out", "could not connect", "failed to connect", "timed out", "timeout",
            "deadline exceeded", "unreachable", "no route to host", "no such host", "unknownhost",
            "unknown host", "broken pipe", "premature end", "end of stream", "x509", "certificate", "sslhandshake", "pkix",
            "service unavailable", "bad gateway", "gateway timeout", "internal server error",
            "mcp transport", "transport error", "unauthorized", "forbidden", "too many requests",
            "invalid token", "invalid_token", "invalid api key", "unsupported protocol",
            "page not found", "server not found", "service not found", "route not found",
            "endpoint not found", "method not found", "tool not found", "-32601",
            "no healthy upstream", "connection aborted", "econnrefused", "service temporarily unavailable",
            "stream closed", "dial tcp");
    /** A gateway or MCP lookup that failed, in quoted form: {@code tool "x" not found}; quotes may be escaped. */
    private static final Pattern GATEWAY_NOT_FOUND = Pattern.compile(
            "\\b(?:tool|method|server|service|route|endpoint|page)s? \\\\?\"[^\"]{1,80}\\\\?\" not found");
    /** Short words that need a word boundary. */
    private static final Pattern INFRASTRUCTURE_WORDS = Pattern.compile("\\b(eof|tls)\\b");
    /** An HTTP status of the server class, or one that names a broken setup (auth, rate limit, timeout). */
    private static final Pattern INFRASTRUCTURE_STATUS = Pattern.compile("\\b(5\\d\\d|401|403|407|408|429)\\b");

    private static final String REFUSED_STATUSES = "(?:400|405|409|410|413|414|415|416|422)";

    /** Wording a backend uses to refuse a request it understood. */
    private static final List<String> REFUSAL_PHRASES = List.of(
            "bad_data", "parse error", "unknown metric", "unknown resource", "bad request", "unprocessable",
            "invalid argument", "invalid parameter", "invalid query", "notfound");
    /** A refused HTTP status, only in HTTP context: never a bare number, a port, an id or a path part. */
    private static final Pattern REFUSAL_STATUS = Pattern.compile(
            "\\b" + REFUSED_STATUSES + " (?:client error|bad request|unprocessable)"
                    + "|\\b(?:status|code|http(?:/1\\.[01])?)[ :=]+" + REFUSED_STATUSES + "\\b");
    /**
     * Kubernetes names a plural resource kind (with its group) and the object:
     * {@code nodes "rig1" not found}, {@code deployments.apps "web" not found}; quotes may be escaped.
     * A bare 404 is not proof: a missing route looks the same, so only a named resource counts.
     */
    private static final Pattern RESOURCE_NOT_FOUND = Pattern.compile(
            "\\b(?!(?:tools|methods|servers|pages)\\b)[a-z]++(?<=[a-z]s)(?:\\.[a-z0-9-]++)*+ \\\\?\"[a-z0-9.-]++\\\\?\" not found");

    private FailureBlame() {}

    /** The failed agents of a thread, split by whose failure each is; each set is sorted. */
    record Split(Set<String> infrastructure, Set<String> agent) {}

    /**
     * Splits the failed agents (the keys of {@code signals}, whose values are the signal texts)
     * by {@link #of}, reading each agent's published failureType and last error from the maps; an
     * agent absent from a map (for example after a restart) counts as infrastructure.
     */
    static Split split(Map<String, String> signals, Map<String, String> types, Map<String, String> errors) {
        var infrastructure = new TreeSet<String>();
        var agent = new TreeSet<String>();
        signals.forEach((name, content) -> {
            Blame blame = of(types.get(name), errors.get(name), content);
            (blame == Blame.AGENT ? agent : infrastructure).add(name);
        });
        return new Split(infrastructure, agent);
    }

    /**
     * Whose failure it is. {@code lastError} is the last tool error the signal carried (may be
     * empty), {@code content} is the signal's text; {@code failureType} is the published id.
     */
    static Blame of(String failureType, String lastError, String content) {
        String type = failureType == null ? "" : failureType.toLowerCase(Locale.ROOT);
        if (!JUDGED_BY_TEXT.contains(type)) {
            return Blame.INFRASTRUCTURE;
        }
        String text = evidence(lastError, content);
        return !showsBrokenBackend(text) && showsRefusal(text) ? Blame.AGENT : Blame.INFRASTRUCTURE;
    }

    /** The last tool error when there is one, else the signal text, lower case; empty when neither exists. */
    private static String evidence(String lastError, String content) {
        String chosen = lastError == null || lastError.isBlank() ? content : lastError;
        return chosen == null ? "" : chosen.toLowerCase(Locale.ROOT);
    }

    /** True when the error text shows the tool, its backend or the network failing. */
    static boolean showsBrokenBackend(String lowerText) {
        return INFRASTRUCTURE_PHRASES.stream().anyMatch(lowerText::contains)
                || INFRASTRUCTURE_WORDS.matcher(lowerText).find()
                || GATEWAY_NOT_FOUND.matcher(lowerText).find()
                || INFRASTRUCTURE_STATUS.matcher(lowerText).find();
    }

    /** True when the error text shows the backend answered and refused the request. */
    static boolean showsRefusal(String lowerText) {
        return REFUSAL_PHRASES.stream().anyMatch(lowerText::contains)
                || REFUSAL_STATUS.matcher(lowerText).find()
                || RESOURCE_NOT_FOUND.matcher(lowerText).find();
    }
}
