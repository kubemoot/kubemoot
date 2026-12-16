package ai.kubemoot.agent.nats;

import java.util.Set;
import java.util.concurrent.ConcurrentHashMap;

/**
 * The requests for help that a thread made and has no outcome for yet. While one is outstanding the coordinator
 * does not settle the thread, because the help (a colleague at the table, a sub-crew's report) is evidence the table
 * has yet to weigh. The hold has no timer: it ends on the operator's status for the request (the help is ready, or
 * the request was refused, failed or ended), or when a person stops the turn, which closes the thread whatever is
 * outstanding.
 */
final class RecruitHold {

    /** The phases of a request that is still on its way: nothing is ready and nothing has ended. */
    private static final Set<String> IN_PROGRESS = Set.of("Pending", "NeedsApproval", "Approved", "Seating", "Forming", "Waking");

    private final Set<String> outstanding = ConcurrentHashMap.newKeySet();

    /** A request was published: the thread holds until its status says the help is there or is not coming. */
    void begin(String requestId) {
        if (requestId != null && !requestId.isBlank()) {
            outstanding.add(requestId);
        }
    }

    /** Applies the operator's status of a request; a phase that is no longer on its way ends the hold. */
    void apply(String requestId, String phase) {
        if (requestId != null && !IN_PROGRESS.contains(phase)) {
            outstanding.remove(requestId);
        }
    }

    /** True while a request has no outcome. */
    boolean holding() {
        return !outstanding.isEmpty();
    }

    boolean has(String requestId) {
        return outstanding.contains(requestId);
    }
}
