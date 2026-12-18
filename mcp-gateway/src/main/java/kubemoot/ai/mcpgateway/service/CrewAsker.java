package kubemoot.ai.mcpgateway.service;

import java.util.concurrent.CompletableFuture;

/**
 * Asks one crew a question through its Moot's door. The question is accepted or refused at once; the answer
 * arrives when the crew closes its thread.
 */
public interface CrewAsker {

    /** Why a question went unanswered. */
    enum Reason {
        REFUSED("Refused"),
        UNREACHABLE("Unreachable"),
        NO_ANSWER("NoAnswer"),
        TOKEN_UNREADABLE("TokenUnreadable");

        private final String label;

        Reason(String label) {
            this.label = label;
        }

        public String label() {
            return label;
        }
    }

    /** A question that went unanswered, with the reason. */
    class CrewAskException extends Exception {
        private final transient Reason reason;

        public CrewAskException(Reason reason, String detail) {
            super(reason.label() + ": " + detail);
            this.reason = reason;
        }

        public Reason reason() {
            return reason;
        }
    }

    /**
     * Posts the question. Throws when the door refuses it or cannot be reached; the returned future completes
     * with the crew's answer, or exceptionally with a {@link CrewAskException} when the crew ends the question
     * with none.
     */
    CompletableFuture<String> ask(String question) throws CrewAskException;
}
