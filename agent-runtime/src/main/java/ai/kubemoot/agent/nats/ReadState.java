package ai.kubemoot.agent.nats;

import java.util.Collection;
import java.util.HashMap;
import java.util.HashSet;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Optional;
import java.util.OptionalLong;
import java.util.Set;
import java.util.TreeSet;

/**
 * The reading round of one thread's current question: whether its one reading decision was made, the tasks still open,
 * the keys the readers read, and the phase that had settled and waits for them. The live coordinator
 * and the log's reducer each hold one. All methods are synchronized.
 */
final class ReadState {

    /** Held while a decision is concluded, so a reply cannot reopen the thread in the middle of it. */
    private final Object turn = new Object();
    private int question;
    private String keyPrefix = "";
    private boolean decided;
    private boolean deciding;
    private String settledPhase = "";
    private String settledBasis = "";
    private final Map<String, ReadingTask> open = new LinkedHashMap<>();
    private final Set<String> sent = new HashSet<>();
    /** The turn deadline of each sent task, as the coordinator gave it. */
    private final Map<String, Long> deadlines = new HashMap<>();
    private final Set<String> askedReaders = new TreeSet<>();
    private int askedTasks;
    private boolean roundOver;
    private final Set<String> readKeys = new TreeSet<>();
    private final Set<String> silentKeys = new TreeSet<>();

    /** Which question of the thread this is: 0 for the first, one more for each reply that reopened it. */
    synchronized int question() {
        return question;
    }

    /** What opens every stored key of the thread, so a reader may name a key with it or without it. */
    synchronized void keyPrefix(String prefix) {
        keyPrefix = prefix;
    }

    /** A new question on the thread: it has a reading decision of its own. What was read stays read. */
    void newQuestion() {
        synchronized (turn) {
            synchronized (this) {
                dropOpen();
                question++;
                decided = false;
                askedTasks = 0;
                askedReaders.clear();
                roundOver = false;
            }
        }
    }

    /**
     * Runs {@code action} while the thread still asks question {@code asked}, with no new question starting
     * until it returns. False, and it does not run, when the thread has moved on.
     */
    boolean whileAsking(int asked, Runnable action) {
        synchronized (turn) {
            if (asked != question()) {
                return false;
            }
            action.run();
            return true;
        }
    }

    /**
     * The keys of {@code read} that belong to the open task {@code id}: a key or pattern the task names,
     * one a task's pattern covers, or the task's own keys a read pattern covers.
     */
    synchronized Set<String> readBy(String id, Collection<String> read) {
        var task = open.get(id);
        var out = new TreeSet<String>();
        if (task != null) {
            read.forEach(key -> addBelonging(task.keys(), relative(key), out));
        }
        return out;
    }

    private String relative(String key) {
        return !keyPrefix.isEmpty() && key.startsWith(keyPrefix) ? key.substring(keyPrefix.length()) : key;
    }

    private static void addBelonging(List<String> taskKeys, String read, Set<String> out) {
        for (String own : taskKeys) {
            if (UnreadResults.names(own, read)) {
                out.add(read);
            } else if (UnreadResults.names(read, own)) {
                out.add(own);
            }
        }
    }

    /** True once the question's reading decision is made or being made. */
    synchronized boolean decided() {
        return decided;
    }

    /**
     * Takes the question's one reading decision for the settled {@code phase}, which then waits; false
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

    /**
     * The decision of question {@code asked} is made: {@code tasks} are open, none when there is nothing to
     * ask for. False, and nothing changes, when the thread has moved to another question.
     */
    synchronized boolean decided(int asked, List<ReadingTask> tasks) {
        if (asked != question) {
            return false;
        }
        deciding = false;
        tasks.forEach(t -> open.put(t.id(), t));
        askedTasks = tasks.size();
        tasks.forEach(t -> askedReaders.add(t.reader()));
        return true;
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

    /** The tasks sent to {@code agent} and still open. */
    synchronized List<String> sentTasks(String agent) {
        return unanswered().stream().filter(t -> t.reader().equals(agent)).map(ReadingTask::id).toList();
    }

    /** The first task sent to {@code agent} and still open. */
    synchronized Optional<String> sentTo(String agent) {
        return sentTasks(agent).stream().findFirst();
    }

    /** True when {@code id} was sent to {@code agent} and is still open. */
    synchronized boolean isOpenTo(String id, String agent) {
        return sentTasks(agent).contains(id);
    }

    /** Gives the sent task {@code id} until {@code deadline}. */
    synchronized void dueBy(String id, long deadline) {
        if (sent.contains(id)) {
            deadlines.put(id, deadline);
        }
    }

    /**
     * {@code agent} said it is working on task {@code id}, which now has until {@code deadline}. A signal
     * that names no task counts for every task the agent was sent.
     */
    synchronized void stillWorking(String agent, String id, long deadline) {
        sentTasks(agent).stream()
                .filter(task -> id.isEmpty() || task.equals(id))
                .forEach(task -> deadlines.put(task, deadline));
    }

    /** The latest deadline among the tasks sent to {@code agent}, empty when none has one. */
    synchronized OptionalLong latestDeadline(String agent) {
        return sentTasks(agent).stream().filter(deadlines::containsKey).mapToLong(deadlines::get).max();
    }

    /** The sent tasks whose deadline is before {@code now}. */
    synchronized List<ReadingTask> overdue(long now) {
        return unanswered().stream()
                .filter(t -> deadlines.containsKey(t.id()) && deadlines.get(t.id()) < now)
                .toList();
    }

    /** Ends the sent task {@code id}; {@code read} are the keys its reader read and reported on. False when it is not open. */
    synchronized boolean close(String id, Collection<String> read) {
        return end(id, read, readKeys);
    }

    /**
     * Ends the sent task {@code id} of a reader that failed or stood aside: {@code opened} are the keys it
     * read and reported nothing from, so their contents are still not known. False when it is not open.
     */
    synchronized boolean closeWithoutFinding(String id, Collection<String> opened) {
        return end(id, opened, silentKeys);
    }

    private boolean end(String id, Collection<String> keys, Set<String> into) {
        if (!sent.contains(id) || open.remove(id) == null) {
            return false;
        }
        sent.remove(id);
        deadlines.remove(id);
        into.addAll(keys);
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

    /** Drops the open tasks of a thread that closed. The decision stays taken. */
    synchronized void dropOpen() {
        deciding = false;
        open.clear();
        sent.clear();
        deadlines.clear();
        settledPhase = "";
    }

    /** The tasks the question's decision asked for. */
    synchronized int askedTasks() {
        return askedTasks;
    }

    /** The agents the question's decision gave a task. */
    synchronized int askedReaders() {
        return askedReaders.size();
    }

    /** True once for each decision, when it is made and none of its tasks is open. */
    synchronized boolean takeRoundOver() {
        if (!decided || inProgress() || roundOver) {
            return false;
        }
        roundOver = true;
        return true;
    }

    synchronized Set<String> readKeys() {
        return Set.copyOf(readKeys);
    }

    /** The keys read by a reader that reported nothing, and by none that did. */
    synchronized Set<String> silentKeys() {
        var keys = new TreeSet<>(silentKeys);
        keys.removeAll(readKeys);
        return Set.copyOf(keys);
    }

    /** Takes what {@code other} holds. Only one of the two is locked at a time, so no lock order can deadlock. */
    void copyFrom(ReadState other) {
        take(other.detached());
    }

    /** A copy of what this holds now, taken under its own lock; nothing else refers to it. */
    private synchronized ReadState detached() {
        var copy = new ReadState();
        copy.fill(this);
        return copy;
    }

    private synchronized void take(ReadState from) {
        fill(from);
    }

    /** Fills this with what {@code from} holds; the caller holds the lock that guards the one that is shared. */
    private void fill(ReadState from) {
        question = from.question;
        keyPrefix = from.keyPrefix;
        decided = from.decided;
        deciding = from.deciding;
        settledPhase = from.settledPhase;
        settledBasis = from.settledBasis;
        open.clear();
        open.putAll(from.open);
        sent.clear();
        sent.addAll(from.sent);
        deadlines.clear();
        deadlines.putAll(from.deadlines);
        askedTasks = from.askedTasks;
        askedReaders.clear();
        askedReaders.addAll(from.askedReaders);
        roundOver = from.roundOver;
        readKeys.clear();
        readKeys.addAll(from.readKeys);
        silentKeys.clear();
        silentKeys.addAll(from.silentKeys);
    }
}
