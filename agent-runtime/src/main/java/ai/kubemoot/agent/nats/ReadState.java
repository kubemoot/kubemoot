package ai.kubemoot.agent.nats;

import java.util.Collection;
import java.util.HashSet;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Optional;
import java.util.Set;
import java.util.TreeSet;

/**
 * The reading round of one thread: whether its one reading decision was made, the tasks still open,
 * the keys the readers read, and the phase that had settled and waits for them. The live coordinator
 * and the log's reducer each hold one. All methods are synchronized.
 */
final class ReadState {

    private boolean decided;
    private boolean deciding;
    private String settledPhase = "";
    private String settledBasis = "";
    private final Map<String, ReadingTask> open = new LinkedHashMap<>();
    private final Set<String> sent = new HashSet<>();
    private final Set<String> readKeys = new TreeSet<>();

    /** True once the thread's reading decision is made or being made. */
    synchronized boolean decided() {
        return decided;
    }

    /**
     * Takes the thread's one reading decision for the settled {@code phase}, which then waits; false
     * when the thread had it already.
     */
    synchronized boolean claim(String phase, String basis) {
        if (decided) {
            return false;
        }
        decided = true;
        deciding = true;
        settledPhase = phase;
        settledBasis = basis;
        return true;
    }

    /** The decision found nothing to read after all: the thread keeps its decision for later. */
    synchronized void release() {
        decided = false;
        deciding = false;
    }

    /** The decision is made: {@code tasks} are open, none when there is nothing to ask for. */
    synchronized void decided(List<ReadingTask> tasks) {
        deciding = false;
        tasks.forEach(t -> open.put(t.id(), t));
    }

    /** The open tasks that can be sent now. */
    synchronized List<ReadingTask> startable() {
        return ReadingOrder.startable(open.values(), sent);
    }

    /** The tasks sent and not yet answered. */
    synchronized List<ReadingTask> unanswered() {
        return open.values().stream().filter(t -> sent.contains(t.id())).toList();
    }

    synchronized void markSent(String id) {
        if (open.containsKey(id)) {
            sent.add(id);
        }
    }

    /** The task sent to {@code agent} and still open. */
    synchronized Optional<String> sentTo(String agent) {
        return unanswered().stream().filter(t -> t.reader().equals(agent)).map(ReadingTask::id).findFirst();
    }

    /** True when {@code id} was sent to {@code agent} and is still open. */
    synchronized boolean isOpenTo(String id, String agent) {
        return sentTo(agent).filter(id::equals).isPresent();
    }

    /** Ends the sent task {@code id}; {@code read} are the keys its reader read. False when it is not open. */
    synchronized boolean close(String id, Collection<String> read) {
        if (!sent.contains(id) || open.remove(id) == null) {
            return false;
        }
        sent.remove(id);
        readKeys.addAll(read);
        return true;
    }

    /** True while the decision is being made or a task is open. */
    synchronized boolean inProgress() {
        return deciding || !open.isEmpty();
    }

    /**
     * The basis of the settlement that waited in {@code phase}, once the readings are over; taken
     * once. Empty otherwise.
     */
    synchronized Optional<String> takeSettled(String phase) {
        if (inProgress() || !settledPhase.equals(phase)) {
            return Optional.empty();
        }
        settledPhase = "";
        return Optional.of(settledBasis);
    }

    /** The thread entered another phase: nothing waits any more. */
    synchronized void clearSettled() {
        settledPhase = "";
    }

    /** Drops the open tasks, of a thread that closed or reopened. The decision stays taken. */
    synchronized void dropOpen() {
        deciding = false;
        open.clear();
        sent.clear();
        settledPhase = "";
    }

    synchronized Set<String> readKeys() {
        return Set.copyOf(readKeys);
    }

    synchronized void copyFrom(ReadState other) {
        synchronized (other) {
            decided = other.decided;
            deciding = other.deciding;
            settledPhase = other.settledPhase;
            settledBasis = other.settledBasis;
            open.clear();
            open.putAll(other.open);
            sent.clear();
            sent.addAll(other.sent);
            readKeys.clear();
            readKeys.addAll(other.readKeys);
        }
    }
}
