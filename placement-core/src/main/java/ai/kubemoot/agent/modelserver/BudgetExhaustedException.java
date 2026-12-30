package ai.kubemoot.agent.modelserver;

/**
 * Thrown when the Moot's budget for the current window is used up, so the placement service made no
 * call. It is a failure the coordinator names to the person, with the dimension, the figures and the
 * time the window resets. It is never retried, never waited out and never mapped to another cause: the
 * Moot's limit is the answer.
 */
public class BudgetExhaustedException extends IllegalStateException {

    /** The cause, as the person reads it. */
    public static final String MESSAGE = "this Moot has used its budget for this window";

    private final String dimension;
    private final long used;
    private final long limit;
    private final String resetsAt;

    public BudgetExhaustedException(String dimension, long used, long limit, String resetsAt) {
        super(MESSAGE + ": " + dimension + " " + used + " of " + limit + ", resets at " + resetsAt);
        this.dimension = dimension;
        this.used = used;
        this.limit = limit;
        this.resetsAt = resetsAt;
    }

    public String dimension() {
        return dimension;
    }

    public long used() {
        return used;
    }

    public long limit() {
        return limit;
    }

    /** When the window ends, as an ISO-8601 instant. */
    public String resetsAt() {
        return resetsAt;
    }

    /**
     * What the coordinator tells the person: the dimension, the figures, when the window resets, and that
     * no model call was made for the question.
     */
    public String answer() {
        return "This question could not be answered: the " + label(dimension) + " budget for this window is used up ("
                + used + " of " + limit + "). No model call was made for this question. Ask again after the window "
                + "resets at " + resetsAt + ".";
    }

    private static String label(String dimension) {
        return WireFields.TOKENS.equals(dimension) ? "token" : "call-seconds";
    }

    /** True when {@code e} or one of its causes is a {@link BudgetExhaustedException}. */
    public static boolean causes(Throwable e) {
        return from(e) != null;
    }

    /** The {@link BudgetExhaustedException} in {@code e}'s chain, or null. */
    public static BudgetExhaustedException from(Throwable e) {
        for (Throwable t = e; t != null; t = t.getCause() == t ? null : t.getCause()) {
            if (t instanceof BudgetExhaustedException b) {
                return b;
            }
        }
        return null;
    }
}
