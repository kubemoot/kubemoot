package ai.kubemoot.agent.nats;

import java.util.Set;
import java.util.concurrent.ConcurrentHashMap;

/**
 * The calls to other crews that a thread made and has no outcome for yet. The Moot's door puts a peer_answer with
 * the outcome {@code calling} into the thread when it admits a call and another with the call's end when it has
 * one (the callee's answer, a refusal, the callee being unavailable, a failure), both naming the call by its
 * request id. While a call is outstanding the coordinator does not settle the thread, because the answer is
 * evidence the table has yet to weigh. The hold has no timer: it ends on the call's outcome, or when a person
 * stops the turn, which closes the thread whatever is outstanding. The log of the thread rebuilds it after a
 * restart, because both messages are in it.
 */
final class PeerCallHold {

    /** The outcome of the peer_answer the door sends when it admits a call: the call is made, with no end yet. */
    static final String CALLING = "calling";

    private final Set<String> outstanding = ConcurrentHashMap.newKeySet();

    /**
     * Applies one peer_answer of the thread.
     *
     * @return true when the message only says a call began, and so is no answer to put before the table
     */
    boolean apply(String requestId, String outcome) {
        boolean began = CALLING.equals(outcome);
        if (requestId != null && !requestId.isBlank()) {
            if (began) {
                outstanding.add(requestId);
            } else {
                outstanding.remove(requestId);
            }
        }
        return began;
    }

    /** True while a call has no outcome. */
    boolean holding() {
        return !outstanding.isEmpty();
    }

    /** How many calls have no outcome. */
    int outstanding() {
        return outstanding.size();
    }
}
