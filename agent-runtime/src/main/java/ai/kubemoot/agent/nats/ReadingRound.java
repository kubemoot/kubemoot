package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.logging.LogContent;
import ai.kubemoot.agent.nats.DiscussionOrchestrator.ThreadState;
import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import java.util.ArrayList;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.stream.StreamSupport;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

/**
 * The coordinator's side of the reading round. When a phase has settled and stored results are unread
 * and some agent can read them, the coordinator decides once who reads what, sends each reader a task,
 * and holds the settlement until every task has a reply, a failure or a missed deadline.
 */
final class ReadingRound {

    /** The coordinator's message that gives one agent stored results to read. */
    static final String MSG_READING_TASK = "reading_task";
    /** On a task and on the signal that answers it: the task. */
    static final String FIELD_READING = "reading";
    /** On the signal that answers a task: the keys the agent read. */
    static final String FIELD_READ_KEYS = "readKeys";
    /** The resume field that says an agent holds a tool that reads stored results. */
    static final String RESUME_READS = "readsWorkspace";

    private static final Logger log = LoggerFactory.getLogger(ReadingRound.class);
    private static final ObjectMapper MAPPER = new ObjectMapper();

    private final DiscussionOrchestrator coordinator;

    ReadingRound(DiscussionOrchestrator coordinator) {
        this.coordinator = coordinator;
    }

    /**
     * Starts the thread's reading round for the phase that has settled on {@code basis}; true when the
     * settlement now waits for it. False, and nothing changes, when the thread had its decision, no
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
        coordinator.submitLlm(() -> decide(state, basis, readers));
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
    private void decide(ThreadState state, String basis, Map<String, String> readers) {
        List<ReadingTask> tasks = List.of();
        try {
            var groups = coordinator.unreadGroups(state);
            if (groups.isEmpty()) {
                state.readings.release();
                return;
            }
            tasks = ask(state, groups, readers);
        } catch (Exception e) {
            log.warn("Thread {} - no reading decision: {}", state.threadId, LogContent.reason(e));
        }
        if (state.phase == DiscussionOrchestrator.Phase.CLOSED) {
            state.readings.dropOpen();
            return;
        }
        state.readings.decided(coordinator.recorder().readingDecided(state, basis, tasks) ? tasks : List.of());
        send(state);
    }

    private List<ReadingTask> ask(ThreadState state, List<UnreadResults.Unread> groups, Map<String, String> readers)
            throws java.io.IOException {
        String prompt = ReadingDecision.prompt(state.userQuery, groups, String.join("", readers.values()));
        var reply = coordinator.decisionCall(state, prompt);
        JsonNode answer = MAPPER.readTree(DiscussionOrchestrator.stripCodeFence(reply));
        var tasks = ReadingDecision.tasks(answer, readers.keySet(), groups);
        log.info("Thread {} - reading decision over {} unread groups: {} tasks for {}", state.threadId,
                groups.size(), tasks.size(), tasks.stream().map(ReadingTask::reader).toList());
        return tasks;
    }

    /** Sends every task that can be sent now. */
    private void send(ThreadState state) {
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
                    ReadingDecision.taskText(state.userQuery, task), Map.of(FIELD_READING, task.id()),
                    coordinator.recorder().taskMessageId(state, task.id(), MSG_READING_TASK));
        } catch (RuntimeException e) {
            log.warn("Thread {} - reading task for {} not sent: {}", state.threadId, task.reader(),
                    LogContent.reason(e));
            ended(state, task.reader());
        }
    }

    /**
     * An agent's turn-ending signal. A failure ends the reading it was sent; any other signal ends it only
     * when it names the task, and a late signal of an earlier turn leaves the agent still awaited.
     */
    void signalled(ThreadState state, String agent, String signal, JsonNode msg) {
        if (isCoordinatorMade(msg)) {
            return;
        }
        if (DiscussionOrchestrator.MSG_FAILURE.equals(signal)) {
            ended(state, agent);
            return;
        }
        String task = msg.path("metadata").path(FIELD_READING).asText("");
        if (state.readings.isOpenTo(task, agent)) {
            state.readings.close(task, readKeys(msg));
            send(state);
        } else if (state.readings.sentTo(agent).isPresent()) {
            coordinator.openTurnDeadline(state, agent);
        }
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
        state.readings.unanswered().forEach(task -> publish(state, task));
        send(state);
    }

    /** True for the failure the coordinator itself published for an agent that missed its deadline. */
    static boolean isCoordinatorMade(JsonNode msg) {
        return "coordinator".equals(msg.path("metadata").path("synthesizedBy").asText(""));
    }

    static Set<String> readKeys(JsonNode msg) {
        var keys = new LinkedHashSet<String>();
        var listed = new ArrayList<JsonNode>();
        msg.path("metadata").path(FIELD_READ_KEYS).forEach(listed::add);
        listed.stream().filter(JsonNode::isTextual).map(JsonNode::asText).forEach(keys::add);
        return keys;
    }
}
