package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.chat.ToolOutcome;

import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Set;
import java.util.TreeSet;
import java.util.regex.Pattern;
import java.util.stream.Collectors;

/**
 * Whose failure a failure signal is. A failure is the agent's own only on positive proof that a
 * working backend answered and refused the request (a refused query, a missing resource): a
 * refusal marker in the last tool error or the signal text, and no sign of a broken backend.
 * Everything else is infrastructure: no evidence, a paraphrase such as "the tool returned an
 * error", ambiguous text, or any failureType that is not about tool results (a model server, the
 * gateway, a time or context limit). The cause is read from what the signal already carries: its
 * failureType, then the last tool error text. No outage is ever hidden as an agent's own failure.
 *
 * <p>{@code no_usable_data} is itself such proof, because it is published only when
 * {@link #sourcesAnswered} holds. It is infrastructure only when the agent's own words name a broken
 * backend: a program in a sandbox can print an outage in a call that succeeded. When neither the
 * tool nor the agent says so, the outage is not seen.
 */
final class FailureBlame {

    enum Blame { INFRASTRUCTURE, AGENT }

    /** failureType values (ToolCallFailure.FailureType names, lower case) judged by the error text. */
    private static final Set<String> JUDGED_BY_TEXT = Set.of(
            "same_tool_repeated", "too_many_tool_failures", "gather_failed", "iterations_exhausted");

    /** A reply that spent its token limit before an answer: the source was there, the agent did not finish. */
    private static final String REPLY_CUT = "reply_cut";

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
    private static final Pattern INFRASTRUCTURE_WORDS = Pattern.compile("\\b(eof|tls|enotfound)\\b");
    /** An HTTP status of the server class, or one that names a broken setup (auth, rate limit, timeout). */
    private static final String BROKEN_STATUSES = "(?:5\\d\\d|401|403|407|408|429)";
    private static final Pattern INFRASTRUCTURE_STATUS = Pattern.compile("\\b" + BROKEN_STATUSES + "\\b");
    /** The same statuses in HTTP context: in prose a bare number can be a version or a count. */
    private static final Pattern STATUS_AFTER_ITS_WORD = Pattern.compile(
            "\\b(?:status|code|error|https?(?:/[12](?:\\.[01])?)?)[ :=]+" + BROKEN_STATUSES + "\\b");
    private static final Pattern STATUS_BEFORE_ITS_WORD = Pattern.compile(
            "\\b" + BROKEN_STATUSES + " (?:server|client|error|response|status)\\b");
    /** How much of each end of one error {@link #evidenceOf} keeps, and how many errors. */
    private static final int EVIDENCE_END_CHARS = 200;
    private static final int EVIDENCE_ERRORS = 5;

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
        if (REPLY_CUT.equals(type)) {
            return Blame.AGENT;
        }
        if (SignalVerdicts.NO_USABLE_DATA.equals(type)) {
            return namesBrokenBackend(lower(lastError)) || namesBrokenBackend(lower(content))
                    ? Blame.INFRASTRUCTURE : Blame.AGENT;
        }
        if (!JUDGED_BY_TEXT.contains(type)) {
            return Blame.INFRASTRUCTURE;
        }
        return provesRefusal(evidence(lastError, content)) ? Blame.AGENT : Blame.INFRASTRUCTURE;
    }

    /**
     * True when the runtime's record proves the agent's sources answered: a call succeeded, and the backend
     * of every failed call answered and refused the request. No call at all, or one error that does not prove
     * a refusal, is no proof.
     */
    static boolean sourcesAnswered(ToolOutcome tools) {
        return tools != null && tools.anyCallSucceeded() && tools.errors().stream().allMatch(FailureBlame::provesRefusal);
    }

    /**
     * The errors to publish as the cause, shortened at the middle since a cause can stand at either end. When
     * some do not prove a refusal, only those are given: a refusal beside them would hide what they say.
     */
    static String evidenceOf(List<String> errors) {
        var unproven = errors.stream().filter(e -> !provesRefusal(e)).toList();
        return (unproven.isEmpty() ? errors : unproven).stream().limit(EVIDENCE_ERRORS)
                .map(FailureBlame::shorten).collect(Collectors.joining("; "));
    }

    private static String shorten(String error) {
        return error.length() <= 2 * EVIDENCE_END_CHARS ? error
                : error.substring(0, EVIDENCE_END_CHARS) + " ... " + error.substring(error.length() - EVIDENCE_END_CHARS);
    }

    private static boolean provesRefusal(String error) {
        String text = lower(error);
        return !showsBrokenBackend(text) && showsRefusal(text);
    }

    /** The last tool error when there is one, else the signal text, lower case; empty when neither exists. */
    private static String evidence(String lastError, String content) {
        String chosen = lastError == null || lastError.isBlank() ? content : lastError;
        return lower(chosen);
    }

    private static String lower(String text) {
        return text == null ? "" : text.toLowerCase(Locale.ROOT);
    }

    /**
     * True when prose names a broken backend, in words or by an HTTP status in context. A bare number is no
     * sign of one there: an agent's report holds versions and counts that look like a status.
     */
    private static boolean namesBrokenBackend(String lowerText) {
        return INFRASTRUCTURE_PHRASES.stream().anyMatch(lowerText::contains)
                || INFRASTRUCTURE_WORDS.matcher(lowerText).find()
                || GATEWAY_NOT_FOUND.matcher(lowerText).find()
                || namesBrokenStatus(lowerText);
    }

    private static boolean namesBrokenStatus(String lowerText) {
        return STATUS_AFTER_ITS_WORD.matcher(lowerText).find() || STATUS_BEFORE_ITS_WORD.matcher(lowerText).find();
    }

    /** True when the error text shows the tool, its backend or the network failing. */
    static boolean showsBrokenBackend(String lowerText) {
        return namesBrokenBackend(lowerText) || INFRASTRUCTURE_STATUS.matcher(lowerText).find();
    }

    /** True when the error text shows the backend answered and refused the request. */
    static boolean showsRefusal(String lowerText) {
        return REFUSAL_PHRASES.stream().anyMatch(lowerText::contains)
                || REFUSAL_STATUS.matcher(lowerText).find()
                || RESOURCE_NOT_FOUND.matcher(lowerText).find();
    }
}
