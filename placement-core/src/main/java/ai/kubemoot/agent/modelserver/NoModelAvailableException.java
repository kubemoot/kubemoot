package ai.kubemoot.agent.modelserver;

/**
 * Thrown when no ready model server offers any model a call could use: the crew cannot be served
 * right now, whatever model the call asks for. It is a failure, not a stand-aside, and the
 * coordinator names it to the person ({@link #MESSAGE}) instead of saying no agent contributed.
 */
public class NoModelAvailableException extends IllegalStateException {

    /** The cause, as the person reads it. */
    public static final String MESSAGE = "no model server can serve this crew right now";

    public NoModelAvailableException(String detail) {
        super(MESSAGE + ": " + detail);
    }

    /** True when {@code e} or one of its causes is a {@link NoModelAvailableException}. */
    public static boolean causes(Throwable e) {
        for (Throwable t = e; t != null; t = t.getCause() == t ? null : t.getCause()) {
            if (t instanceof NoModelAvailableException) {
                return true;
            }
        }
        return false;
    }
}
