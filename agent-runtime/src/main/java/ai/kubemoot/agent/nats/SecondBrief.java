package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.chat.ChatService;
import ai.kubemoot.agent.logging.LogContent;
import ai.kubemoot.agent.nats.DiscussionOrchestrator.ThreadState;
import com.fasterxml.jackson.databind.ObjectMapper;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Optional;
import java.util.Set;
import java.util.TreeSet;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

/**
 * The coordinator's side of the second brief. Its synthesis call is offered {@link SecondBriefTool} once
 * for a question; a call of it takes the thread from SYNTHESIZING back to EVALUATING with the agents it
 * names, and the normal edges lead to a synthesis that carries no tool. Nothing here reads a finding or
 * waits on a clock: the model decides, and each asked agent ends its turn by signal or missed deadline.
 */
final class SecondBrief {

    static final String FILE = "second-brief.md";
    /** The coordinator's message that briefs one agent again. */
    static final String MSG_SECOND_BRIEF = "second_brief";
    /** The field of thread_close's metadata. */
    static final String FIELD_CLOSE = "secondBrief";
    /** The reason of the phase the second gathering enters. */
    static final String REASON = "second_brief";

    private static final Logger log = LoggerFactory.getLogger(SecondBrief.class);
    private static final ObjectMapper MAPPER = new ObjectMapper();

    private final DiscussionOrchestrator coordinator;
    private final int maxRounds;

    SecondBrief(DiscussionOrchestrator coordinator, Optional<Integer> maxRounds) {
        this.coordinator = coordinator;
        this.maxRounds = maxRounds == null ? 0 : Math.max(0, Math.min(1, maxRounds.orElse(0)));
    }

    boolean enabled() {
        return maxRounds > 0;
    }

    /** The tool for this synthesis; empty when the archetype allows none, it is spent or nobody can be asked. */
    Optional<SecondBriefTool> offer(ThreadState state) {
        if (!enabled() || state.secondBrief.taken() || state.stopped) {
            return Optional.empty();
        }
        var agents = gatherers(coordinator.loadCrewResumes());
        return agents.isEmpty() ? Optional.empty() : Optional.of(new SecondBriefTool(agents));
    }

    /** The crew's agents that gather: every one that is neither an analyst, a researcher nor the coordinator. */
    private Set<String> gatherers(String resumes) {
        var names = new TreeSet<String>();
        if (resumes == null || resumes.isBlank()) {
            return names;
        }
        try {
            MAPPER.readTree(resumes).forEach(n -> {
                String role = n.path("role").asText("");
                if (role.isEmpty() || "tooler".equalsIgnoreCase(role)) {
                    names.add(n.path("name").asText(""));
                }
            });
        } catch (Exception e) {
            log.warn("Could not read who can be briefed again: {}", LogContent.reason(e));
        }
        names.remove("");
        names.remove(coordinator.coordinatorName());
        return names;
    }

    /**
     * Carries out what the synthesis call asked through the tool it was offered; true when it asked for
     * something, so this synthesis publishes nothing. The move from SYNTHESIZING is a state transition: a
     * call that arrives when the thread has left that phase (the hard ceiling closed it, say) is dropped.
     * The event is written before any agent is briefed.
     */
    boolean carryOut(ThreadState state, Optional<SecondBriefTool> offered, ChatService.SimpleLlmResult result) {
        var asks = offered.map(SecondBriefTool::asks).orElse(List.of());
        if (asks.isEmpty()) {
            return false;
        }
        if (!takeTransition(state)) {
            log.warn("Thread {} - a second brief arrived while the thread was leaving synthesis; dropped",
                    state.threadId);
            return true;
        }
        try {
            if (state.phase != DiscussionOrchestrator.Phase.SYNTHESIZING
                    || !state.secondBrief.claim(asks, result.inputTokens(), result.outputTokens())) {
                log.warn("Thread {} - a second brief arrived in phase {}; dropped", state.threadId, state.phase);
                return true;
            }
            keepEarlierReports(state);
            var agents = state.secondBrief.asks().stream().map(SecondBriefState.Ask::agent).toList();
            log.info("Thread {} → EVALUATING: the coordinator briefs {} again", state.threadId, agents);
            if (coordinator.enterSecondGathering(state, agents)) {
                state.secondBrief.asks().forEach(ask -> publish(state, ask));
            }
        } finally {
            state.transitioning.set(false);
        }
        return true;
    }

    /**
     * Takes the thread's transition; false when the thread left SYNTHESIZING meanwhile. The sweep that
     * started the synthesis may still hold it when a fast reply arrives, and releases it at once, so a
     * held transition is waited for rather than read as a thread that moved on.
     */
    private static boolean takeTransition(ThreadState state) {
        while (!state.transitioning.compareAndSet(false, true)) {
            if (state.phase != DiscussionOrchestrator.Phase.SYNTHESIZING) {
                return false;
            }
            Thread.yield();
        }
        return true;
    }

    /** The findings the asked agents hold now, so their next report does not take these out of view. */
    private static void keepEarlierReports(ThreadState state) {
        findings(state).forEach((kind, held) -> state.secondBrief.asks().forEach(
                ask -> state.secondBrief.keepEarlier(kind, ask.agent(), held.get(ask.agent()))));
    }

    /**
     * Puts each asked agent's earlier finding ahead of its later one of the same kind, so whatever reads
     * the thread's findings (the review, the synthesis, the answer without a model) reads both reports.
     */
    static void sideBySide(ThreadState state) {
        findings(state).forEach((kind, held) -> state.secondBrief.asks().forEach(
                ask -> held.computeIfPresent(ask.agent(),
                        (agent, now) -> state.secondBrief.withEarlier(kind, agent, now))));
    }

    private static Map<String, Map<String, String>> findings(ThreadState state) {
        return Map.of(CoordinatorWire.AGREE, state.agreeSignals, CoordinatorWire.CONCERN, state.concernSignals,
                CoordinatorWire.BLOCK, state.blockSignals);
    }

    /** True when the phase may settle on enough agrees: not in a second gathering, whose earlier agrees stand. */
    boolean fastPath(boolean configured, ThreadState state) {
        return configured && !state.secondBrief.taken();
    }

    /** A restarted coordinator sends again the briefs of the agents still awaited, under the same message ids. */
    void resume(ThreadState state) {
        state.secondBrief.asks().stream().filter(a -> state.pendingEvaluations.containsKey(a.agent()))
                .forEach(ask -> publish(state, ask));
    }

    private void publish(ThreadState state, SecondBriefState.Ask ask) {
        try {
            coordinator.publishDirected(state, ask.agent(), MSG_SECOND_BRIEF,
                    SecondBriefTool.briefText(state.userQuery, ask), Map.of(),
                    coordinator.recorder().secondBriefMessageId(state, ask.agent(), MSG_SECOND_BRIEF));
        } catch (RuntimeException e) {
            // The agent's deadline ends its turn, and the answer says the part stayed unknown.
            log.warn("Thread {} - the second brief for {} was not sent: {}", state.threadId, ask.agent(),
                    LogContent.reason(e));
        }
    }

    /** Puts the counts of the question's second brief on the close; nothing when it had none. */
    static void close(ThreadState state, Map<String, Object> metadata) {
        if (state.secondBrief.taken()) {
            var counts = new LinkedHashMap<String, Object>();
            counts.put("asked", state.secondBrief.asks().size());
            counts.put("reported", state.secondBrief.reportedCount());
            metadata.put(FIELD_CLOSE, counts);
        }
    }
}
