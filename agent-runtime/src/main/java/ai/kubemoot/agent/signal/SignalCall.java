package ai.kubemoot.agent.signal;

import java.util.List;

/**
 * One call of the signal tool: the agent's verdict. {@code kind} is a declared name; {@code to}
 * names the agent an addressed kind is said to (empty otherwise); {@code statement} is the claim,
 * concern or question; {@code reason} says why; {@code evidence} is a stored-result key or a short
 * quote, or empty. {@code domains} are the domains a concern or question touches, in the agent's own
 * words (empty when it names none). {@code doubted} is the claim of another agent's finding the call doubts and
 * {@code contradiction} what contradicts it: a concern that names both is one that asks that agent to answer.
 * Every text is stripped, never null.
 */
public record SignalCall(String kind, String to, String statement, String reason, String evidence,
                         List<String> domains, String doubted, String contradiction) {

    /** A call that names no doubt. */
    public SignalCall(String kind, String to, String statement, String reason, String evidence,
                      List<String> domains) {
        this(kind, to, statement, reason, evidence, domains, "", "");
    }

    /** A call that names no domains. */
    public SignalCall(String kind, String to, String statement, String reason, String evidence) {
        this(kind, to, statement, reason, evidence, List.of());
    }

    public SignalCall {
        domains = domains == null ? List.of() : domains.stream().map(SignalCall::text)
                .filter(d -> !d.isEmpty()).distinct().toList();
        kind = text(kind);
        to = text(to);
        statement = text(statement);
        reason = text(reason);
        evidence = text(evidence);
        doubted = text(doubted);
        contradiction = text(contradiction);
    }

    /** What the runtime does with this call's kind, from its table. */
    public SignalEffect effect() {
        return SignalEffect.of(kind);
    }

    /**
     * The statement with its reason and evidence, as the published content leads with them:
     * "statement", then "Reason: ..." and "Evidence: ..." on their own lines when given.
     */
    public String stated() {
        var sb = new StringBuilder(statement);
        appendLine(sb, "Reason: ", reason);
        appendLine(sb, "Evidence: ", evidence);
        return sb.toString();
    }

    private static void appendLine(StringBuilder sb, String label, String value) {
        if (value.isEmpty()) {
            return;
        }
        if (!sb.isEmpty()) {
            sb.append('\n');
        }
        sb.append(label).append(value);
    }

    private static String text(String value) {
        return value == null ? "" : value.strip();
    }
}
