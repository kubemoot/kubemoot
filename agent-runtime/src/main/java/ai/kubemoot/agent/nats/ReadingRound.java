package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.chat.UnreadResult;
import ai.kubemoot.agent.logging.LogContent;
import ai.kubemoot.agent.nats.DiscussionOrchestrator.ThreadState;
import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.stream.Collectors;
import java.util.stream.StreamSupport;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

/**
 * The coordinator's side of the reading round. When a phase has settled and stored results are unread
 * and some agent can read them, the coordinator decides once for the question who reads what, sends each reader a task,
 * and holds the settlement until every task has a reply, a failure or a missed deadline.
 */
final class ReadingRound {

    /** The coordinator's message that gives one agent stored results to read. */
    private static final String FIELD_METADATA = "metadata";
    static final String MSG_READING_TASK = "reading_task";
    /** On a task and on the signal that answers it: the task. */
    static final String FIELD_READING = "reading";
    /** On the signal that answers a task: the keys the agent read. */
    static final String FIELD_READ_KEYS = "readKeys";
    /** The resume field that says an agent holds a tool that reads stored results. */
    static final String RESUME_READS = "readsWorkspace";

    static final int MAX_READ_KEYS = 64;

    private static final Logger log = LoggerFactory.getLogger(ReadingRound.class);
    private static final ObjectMapper MAPPER = new ObjectMapper();

    private final DiscussionOrchestrator coordinator;

    ReadingRound(DiscussionOrchestrator coordinator) {
        this.coordinator = coordinator;
    }

    /**
     * Starts the question's reading round for the phase that has settled on {@code basis}; true when the
     * settlement now waits for it. False, and nothing changes, when the question had its decision, no
     * agent can read, or no signal lists an unread result.
     */
    boolean begin(ThreadState state, String basis) {
        if (state.readings.decided() || state.messages.stream().allMatch(m -> m.unread().isEmpty())) {
            return false;
        }
        String resumes = coordinator.loadCrewResumes();
        Map<String, String> readers = readers(resumes);
        if (readers.isEmpty() || !state.readings.claim(state.phase.name(), basis)) {
            return false;
        }
        // The settlement is made: an agent it did not wait for is not waited for now either.
        state.pendingEvaluations.clear();
        state.readings.keyPrefix(coordinator.keyPrefix(state));
        int question = state.readings.question();
        coordinator.submitLlm(() -> decide(state, question, basis, readers));
        return true;
    }

    /** The agents that can read stored results, by name, each with its line of the capability catalog. */
    private Map<String, String> readers(String resumes) {
        var readers = new java.util.LinkedHashMap<String, String>();
        if (resumes == null || resumes.isBlank()) {
            return readers;
        }
        try {
            StreamSupport.stream(MAPPER.readTree(resumes).spliterator(), false)
                    .filter(n -> n.path(RESUME_READS).asBoolean(false))
                    .forEach(n -> readers.put(n.path("name").asText(""), catalogLine(n)));
        } catch (Exception e) {
            log.warn("Could not read which agents can read stored results: {}", LogContent.reason(e));
        }
        readers.remove("");
        readers.remove(coordinator.coordinatorName());
        return readers;
    }

    private static String catalogLine(JsonNode resume) {
        var line = new StringBuilder();
        DiscussionOrchestrator.appendCatalogEntry(line, resume);
        return line.toString();
    }

    /** The one decision call; runs off the sweep. A call that fails or answers badly asks for no reading. */
    private void decide(ThreadState state, int question, String basis, Map<String, String> readers) {
        List<ReadingTask> tasks = List.of();
        boolean nothingUnread = false;
        try {
            var groups = coordinator.unreadGroups(state);
            nothingUnread = groups.isEmpty();
            if (!nothingUnread) {
                tasks = ask(state, question, groups, readers);
            }
        } catch (Exception e) {
            log.warn("Thread {} - no reading decision: {}", state.threadId, LogContent.reason(e));
        }
        // A stop and a reply during the call made this the decision of a question nobody is asking now.
        var asked = tasks;
        boolean unread = !nothingUnread;
        if (state.readings.whileAsking(question, () -> conclude(state, question, basis, unread, asked))) {
            send(state);
        }
    }

    /** What the decision call leaves: the decision given back, dropped with its thread, or logged and open. */
    private void conclude(ThreadState state, int question, String basis, boolean unread, List<ReadingTask> tasks) {
        if (!unread) {
            state.readings.release();
        } else if (state.phase == DiscussionOrchestrator.Phase.CLOSED) {
            state.readings.dropOpen();
        } else {
            boolean logged = coordinator.recorder().readingDecided(state, basis, tasks);
            state.readings.decided(question, logged ? tasks : List.of());
        }
    }

    private List<ReadingTask> ask(ThreadState state, int question, List<UnreadResults.Unread> groups,
                                  Map<String, String> readers) throws java.io.IOException {
        String prompt = ReadingDecision.prompt(state.userQuery, groups, String.join("", readers.values()));
        var reply = coordinator.decisionCall(state, prompt);
        LogContent.debug(log, "Thread {} reading decision reply: {}", state.threadId, reply);
        JsonNode answer = MAPPER.readTree(JsonReply.body(reply));
        var tasks = ReadingDecision.tasks(answer, readers.keySet(), groups, question);
        log.info("Thread {} - reading decision over {} unread groups: {} tasks for {}", state.threadId,
                groups.size(), tasks.size(), tasks.stream().map(ReadingTask::reader).toList());
        return tasks;
    }

    /** Sends every task that can be sent now. */
    private void send(ThreadState state) {
        // A closed thread, one the hard ceiling ended among them, sends no more.
        if (state.phase == DiscussionOrchestrator.Phase.CLOSED) {
            state.readings.dropOpen();
            return;
        }
        for (var task : state.readings.startable()) {
            long deadline = coordinator.openTurnDeadline(state, task.reader());
            state.readings.markSent(task.id());
            if (coordinator.recorder().readingSent(state, task, deadline)) {
                publish(state, task);
            }
        }
    }

    private void publish(ThreadState state, ReadingTask task) {
        try {
            coordinator.publishDirected(state, task.reader(), MSG_READING_TASK,
                    ReadingDecision.taskText(state.userQuery, task, coordinator.storedSource(state)), Map.of(FIELD_READING, task.id()),
                    coordinator.recorder().taskMessageId(state, task.id(), MSG_READING_TASK));
        } catch (RuntimeException e) {
            log.warn("Thread {} - reading task for {} not sent: {}", state.threadId, task.reader(),
                    LogContent.reason(e));
            ended(state, task.reader());
        }
    }

    /**
     * An agent's turn-ending signal. It ends a reading only when it names the task, as its failure or its
     * reply. Any other one, a late signal of an earlier turn or the echo of a failure the coordinator
     * published itself, leaves the reading open, and its reader still has a deadline.
     */
    void signalled(ThreadState state, String agent, String signal, JsonNode msg) {
        String task = msg.path(FIELD_METADATA).path(FIELD_READING).asText("");
        if (!isCoordinatorMade(msg) && state.readings.isOpenTo(task, agent)) {
            if (reportsNothing(signal, msg)) {
                state.readings.closeWithoutFinding(task, state.readings.readBy(task, readKeys(msg)));
            } else {
                state.readings.close(task, state.readings.readBy(task, readKeys(msg)));
            }
            send(state);
        } else if (state.readings.sentTo(agent).isPresent() && !state.pendingEvaluations.containsKey(agent)) {
            coordinator.openTurnDeadline(state, agent);
        }
    }

    /**
     * True when a reader's signal gives no finding: it stood aside, or it failed without the report a
     * reader at its turn limit is asked for.
     */
    static boolean reportsNothing(String signal, JsonNode msg) {
        if (DiscussionOrchestrator.MSG_FAILURE.equals(signal)) {
            return !msg.path(FIELD_METADATA).path(MetaKeys.CLOSING_REPORT).asBoolean(false);
        }
        return DiscussionOrchestrator.MSG_STAND_ASIDE.equals(signal)
                || DiscussionOrchestrator.MSG_DECLINE.equals(signal);
    }

    /** The reading {@code agent} was sent is over with nothing read: it failed or missed its deadline. */
    void ended(ThreadState state, String agent) {
        state.readings.sentTo(agent).ifPresent(task -> {
            state.readings.close(task, List.of());
            send(state);
        });
    }

    /** A restarted coordinator sends again what it had sent (same message ids) and what still waits. */
    void resume(ThreadState state) {
        if (state.phase == DiscussionOrchestrator.Phase.CLOSED) {
            state.readings.dropOpen();
            return;
        }
        state.readings.keyPrefix(coordinator.keyPrefix(state));
        state.readings.unanswered().forEach(task -> publish(state, task));
        send(state);
    }

    /** True for the failure the coordinator itself published for an agent that missed its deadline. */
    static boolean isCoordinatorMade(JsonNode msg) {
        return MetaKeys.BY_COORDINATOR.equals(msg.path(FIELD_METADATA).path(MetaKeys.SYNTHESIZED_BY).asText(""));
    }

    /** The keys a reply lists, bounded: at most {@value #MAX_READ_KEYS} of at most a key's length. */
    static Set<String> readKeys(JsonNode msg) {
        var listed = msg.path(FIELD_METADATA).path(FIELD_READ_KEYS);
        return StreamSupport.stream(listed.spliterator(), false)
                .filter(JsonNode::isTextual)
                .map(JsonNode::asText)
                .filter(k -> k.length() <= UnreadResult.MAX_KEY_CHARS)
                .limit(MAX_READ_KEYS)
                .collect(Collectors.toCollection(LinkedHashSet::new));
    }
}
