package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.logging.LogContent;
import ai.kubemoot.agent.nats.DiscussionOrchestrator.ThreadState;
import ai.kubemoot.agent.util.Stopwatch;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.TreeSet;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

/**
 * What a reading round came to: one log line when the round is over and the same counts on the thread's
 * close, so an export tells stored results read from those opened with nothing reported and those left
 * unread. It only measures; nothing waits on it.
 */
final class ReadingReport {

    /** The field of thread_close's metadata. */
    static final String FIELD = "readingRound";

    private static final Logger log = LoggerFactory.getLogger(ReadingReport.class);

    /**
     * One round: the tasks asked, the agents they went to, the stored results read, opened with nothing
     * reported and left unread, and the seconds it took, -1 when this process did not see it begin.
     */
    record Counts(int question, int tasks, int readers, int read, int openedNothing, int unread, long seconds) {

        Map<String, Object> metadata() {
            var out = new LinkedHashMap<String, Object>();
            out.put("tasks", tasks);
            out.put("readers", readers);
            out.put("read", read);
            out.put("openedNothing", openedNothing);
            out.put("unread", unread);
            if (seconds >= 0) {
                out.put("seconds", seconds);
            }
            return out;
        }
    }

    private ReadingReport() {
    }

    static void started(ThreadState state) {
        state.readingClock = Stopwatch.start();
    }

    /** Logs and keeps the round's counts, once, when its decision is made and no task is open. */
    static void roundOver(DiscussionOrchestrator coordinator, ThreadState state) {
        if (state.readings.takeRoundOver()) {
            keep(coordinator, state);
        }
    }

    /** Puts the counts of the current question's round on the close; a round cut short is counted now. */
    static void close(DiscussionOrchestrator coordinator, ThreadState state, Map<String, Object> metadata) {
        if (!state.readings.decided()) {
            return;
        }
        var counts = state.readingCounts;
        if (counts == null || counts.question() != state.readings.question()) {
            counts = keep(coordinator, state);
        }
        if (counts != null) {
            metadata.put(FIELD, counts.metadata());
        }
    }

    private static Counts keep(DiscussionOrchestrator coordinator, ThreadState state) {
        try {
            var counts = count(coordinator, state);
            state.readingCounts = counts;
            log.info("Thread {} - reading round over: {} tasks for {} readers; stored results read {}, "
                            + "opened with nothing reported {}, unread {}; {} s", state.threadId, counts.tasks(),
                    counts.readers(), counts.read(), counts.openedNothing(), counts.unread(), counts.seconds());
            return counts;
        } catch (RuntimeException e) {
            log.warn("Thread {} - the reading round could not be counted: {}", state.threadId, LogContent.reason(e));
            return null;
        }
    }

    private static Counts count(DiscussionOrchestrator coordinator, ThreadState state) {
        var read = state.readings.readKeys();
        var opened = new TreeSet<>(read);
        opened.addAll(state.readings.silentKeys());
        int all = results(coordinator, state, Set.of());
        int notRead = results(coordinator, state, read);
        int neverOpened = results(coordinator, state, opened);
        var clock = state.readingClock;
        return new Counts(state.readings.question(), state.readings.askedTasks(), state.readings.askedReaders(),
                all - notRead, notRead - neverOpened, neverOpened,
                clock == null ? -1 : clock.elapsedMs() / 1000);
    }

    /** The stored results of the thread that {@code keys} do not cover. */
    private static int results(DiscussionOrchestrator coordinator, ThreadState state, Set<String> keys) {
        List<UnreadResults.Unread> groups = UnreadResults.unread(state.messages,
                () -> coordinator.storedSource(state), Set.of(), keys);
        return groups.stream().mapToInt(UnreadResults.Unread::count).sum();
    }
}
