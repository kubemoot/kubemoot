package ai.kubemoot.agent.nats;

import java.util.Collection;
import java.util.List;
import java.util.Set;
import java.util.stream.Collectors;

/**
 * Which reading tasks can be sent now: one reader takes one reading at a time, so a second task for
 * it waits for the first, while different readers work at once. An agent that can take several turns
 * of a thread at once needs none of this.
 */
final class ReadingOrder {

    private ReadingOrder() {
    }

    /** The unsent tasks of {@code open}, at most one for each reader that has none sent and unanswered. */
    static List<ReadingTask> startable(Collection<ReadingTask> open, Set<String> sent) {
        var busy = open.stream().filter(t -> sent.contains(t.id())).map(ReadingTask::reader)
                .collect(Collectors.toSet());
        return open.stream().filter(t -> !sent.contains(t.id()) && busy.add(t.reader())).toList();
    }
}
