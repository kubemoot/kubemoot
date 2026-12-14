package ai.kubemoot.agent.modelserver;

/**
 * The token counts a model server reported for a finished call. A count the server did not report is 0,
 * and 0 adds nothing to a Moot's token budget: the figures are the server's own, never an estimate.
 */
public record CallUsage(long promptTokens, long completionTokens) {

    /** No usage reported. */
    public static final CallUsage NONE = new CallUsage(0L, 0L);

    public CallUsage {
        promptTokens = Math.max(0L, promptTokens);
        completionTokens = Math.max(0L, completionTokens);
    }

    /** True when the server reported at least one count. */
    public boolean reported() {
        return promptTokens > 0 || completionTokens > 0;
    }
}
