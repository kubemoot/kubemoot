package ai.kubemoot.agent.nats;

import java.util.ArrayList;
import java.util.Collection;
import java.util.HashMap;
import java.util.List;
import java.util.Set;

/**
 * How many reading tasks one agent takes and which open tasks can be sent now. An agent runs up to
 * {@value #AT_ONCE} reading turns at once, each a fresh conversation with its own tool-call allowance,
 * so a decision gives one reader at most that many tasks and they all go out together. Different
 * readers work at once as well.
 */
final class ReadingOrder {

    /**
     * The reading tasks one agent runs at once: the one bound the coordinator sends by and the size of
     * the agent's reading turn pool ({@link ReadingTurns}). Fixed until measured. Three: a turn read one
     * to two groups of stored results within its tool calls, and questions held up to six groups, so
     * three turns cover what one reader was handed; three short conversations are small beside the pod's
     * memory, and their model calls are placed one by one like any other.
     */
    static final int AT_ONCE = 3;

    private ReadingOrder() {
    }

    /** True when {@code reader} can be given another task beside {@code tasks}. */
    static boolean hasRoom(Collection<ReadingTask> tasks, String reader) {
        return tasks.stream().filter(t -> t.reader().equals(reader)).count() < AT_ONCE;
    }

    /** The unsent tasks of {@code open} whose reader has room beside those it was sent and has not answered. */
    static List<ReadingTask> startable(Collection<ReadingTask> open, Set<String> sent) {
        var busy = new HashMap<String, Integer>();
        open.stream().filter(t -> sent.contains(t.id())).forEach(t -> busy.merge(t.reader(), 1, Integer::sum));
        var out = new ArrayList<ReadingTask>();
        for (var task : open) {
            if (!sent.contains(task.id()) && busy.getOrDefault(task.reader(), 0) < AT_ONCE) {
                busy.merge(task.reader(), 1, Integer::sum);
                out.add(task);
            }
        }
        return out;
    }
}
