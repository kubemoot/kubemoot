package ai.kubemoot.agent.nats;

import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Set;
import java.util.TreeSet;
import java.util.regex.Pattern;

/**
 * Whose failure a failure signal is. A failure is infrastructure when a tool, its backend, a
 * model server or the cluster is broken or unreachable (an operator fixes it), and the agent's
 * own when its tools answered and it still could not get a usable result: its query was refused
 * as invalid, the thing it asked for does not exist, or it ran out of turns or data. The cause is
 * read from what the signal already carries: its failureType, then the last tool error text.
 * Unknown or missing evidence counts as infrastructure, so nothing broken is hidden.
 */
final class FailureBlame {

    enum Blame { INFRASTRUCTURE, AGENT }

    /** failureType values (ToolCallFailure.FailureType names, lower case) judged by the error text. */
    private static final String SAME_TOOL_REPEATED = "same_tool_repeated";
    private static final String TOO_MANY_TOOL_FAILURES = "too_many_tool_failures";
    /** failureType values that are the agent's own unless the error text shows a broken backend. */
    private static final Set<String> AGENT_OWN = Set.of("gather_failed", "iterations_exhausted");
    /** failureType values where the agent's own blame needs proof that the backend answered and refused. */
    private static final Set<String> NEEDS_REFUSAL = Set.of(SAME_TOOL_REPEATED, TOO_MANY_TOOL_FAILURES);

    /** The tool or its backend could not be reached or failed on its side. */
    private static final List<String> INFRASTRUCTURE_PHRASES = List.of(
            "connection refused", "connectexception", "connection reset", "connect timed out",
            "timed out", "timeout", "unreachable", "no route to host", "unknownhost",
            "unknown host", "broken pipe", "premature end", "end of stream",
            "service unavailable", "bad gateway", "gateway timeout", "internal server error",
            "mcp transport", "transport error", "unauthorized", "forbidden", "too many requests");
    /** An HTTP status of the server class, or one that names a broken setup (auth, rate limit, timeout). */
    private static final Pattern INFRASTRUCTURE_STATUS = Pattern.compile("\\b(5\\d\\d|401|403|407|408|429)\\b");

    /** The backend answered and refused the request itself. */
    private static final List<String> REFUSAL_PHRASES = List.of(
            "bad request", "not found", "bad_data", "invalid", "unprocessable", "parse error",
            "unknown metric", "unknown resource", "no such", "does not exist", "unsupported");
    private static final Pattern REFUSAL_STATUS = Pattern.compile("\\b(400|404|405|409|410|413|414|415|416|422)\\b");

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
        boolean agentOwn = AGENT_OWN.contains(type);
        if (!agentOwn && !NEEDS_REFUSAL.contains(type)) {
            return Blame.INFRASTRUCTURE;
        }
        String text = evidence(lastError, content);
        if (showsBrokenBackend(text)) {
            return Blame.INFRASTRUCTURE;
        }
        return agentOwn || showsRefusal(text) ? Blame.AGENT : Blame.INFRASTRUCTURE;
    }

    /** The last tool error when there is one, else the signal text, lower case; empty when neither exists. */
    private static String evidence(String lastError, String content) {
        String chosen = lastError == null || lastError.isBlank() ? content : lastError;
        return chosen == null ? "" : chosen.toLowerCase(Locale.ROOT);
    }

    /** True when the error text shows the tool, its backend or the network failing. */
    static boolean showsBrokenBackend(String lowerText) {
        return INFRASTRUCTURE_PHRASES.stream().anyMatch(lowerText::contains)
                || INFRASTRUCTURE_STATUS.matcher(lowerText).find();
    }

    /** True when the error text shows the backend answered and refused the request. */
    static boolean showsRefusal(String lowerText) {
        return REFUSAL_PHRASES.stream().anyMatch(lowerText::contains)
                || REFUSAL_STATUS.matcher(lowerText).find();
    }
}
