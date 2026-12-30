package ai.kubemoot.agent.nats;

import java.util.Map;
import java.util.Set;

/**
 * The words of the coordinator log: the field names inside an event's {@code data} and
 * the names a signal is recorded under. The recorder writes them and the reducer reads
 * them, so they are defined once, here. The JSON Schema ({@code coordinator-event.json})
 * is the published form of the same names.
 */
final class CoordinatorWire {

    // --- fields of data ---
    static final String AGENT = "agent";
    static final String PHASE = "phase";
    static final String SIGNAL = "signal";
    static final String MESSAGE_ID = "messageId";
    /** The event field holding the highest discussion stream sequence applied when the event was written. */
    static final String DISCUSS_SEQ = "discussSeq";
    static final String LAST_SIGNAL_AT = "lastSignalAt";
    static final String PHASE_STARTED_AT = "phaseStartedAt";
    static final String ADVISORY_PENDING = "advisoryPending";
    static final String ROSTER = "roster";
    static final String PENDING = "pending";
    static final String ASKS = "asks";
    static final String STARTED_AT = "startedAt";
    static final String TOKENS = "tokens";
    static final String DEADLINE_AT = "deadlineAt";
    static final String RESEARCHER = "researcher";
    static final String CAPACITY_REASON = "capacityReason";
    static final String TOO_LARGE_MODEL = "tooLargeModel";
    static final String MODEL = "model";
    static final String SYNTHESIZED = "synthesized";
    static final String FAILED_SOURCES = "failedSources";
    static final String CAUSE = "cause";
    static final String REASON = "reason";
    static final String CHANNEL = "channel";
    // --- fields of question_asked and question_answered, and of a signal that answers a question ---
    static final String QUESTION_ID = "questionId";
    static final String ASKER = "asker";
    static final String TARGET = "target";
    static final String QUESTION = "question";
    /** On question_asked raised from a concern: the whole concern, which stands as the asker's concern when no recheck happens. */
    static final String FINDING = "finding";
    static final String REFUSAL = "refusal";
    /** On question_asked and question_answered: the question re-convenes an owner for a concern, not a recheck. */
    static final String REENGAGED = "reengaged";
    /** On question_answered: the extra round changed the finding or the answer. */
    static final String CHANGED = "changed";
    /** On thread_closed: why the review was skipped by the archetype's review.when (absent when it was not). */
    static final String REVIEW_SKIPPED = "reviewSkipped";
    /** On thread_closed: how many extra rounds the discussion ran, and how many of them changed the finding or the answer. */
    static final String EXTRA_ROUNDS = "extraRounds";
    static final String EXTRA_ROUNDS_CHANGED = "extraRoundsChanged";
    /** On question_answered of a re-engagement: what the owner answered, or its stated reason. */
    static final String ANSWER = "answer";
    /** On signal_applied: the signal answers a clarifying question, so it replaces the agent's earlier verdict. */
    static final String REVISES = "revises";

    // --- fields of reading_decided and reading_sent, and of a signal that ends a reading ---
    /** The reading task an event is about. */
    static final String READING = "reading";
    /** On reading_sent: the agent asked to read. */
    static final String READER = "reader";
    /** On a signal that ends a reading: the keys its reader read. */
    static final String READ_KEYS = "readKeys";
    static final String SILENT_KEYS = "silentKeys";
    /** On a failure for a silent agent: its other reading tasks the same missed deadline ended. */
    static final String ALSO_ENDED = "alsoEnded";
    /** On reading_decided: the tasks the coordinator gave. */
    static final String TASKS = "tasks";
    /** In a task of reading_decided: the keys to read. */
    static final String KEYS = "keys";
    /** In a task of reading_decided: what to find. */
    static final String FIND = "find";

    // --- values of the synthesis_done outcome that are not the synthesis call's ---
    /** Tools ran and the discussion held no fact, so the answer says no data was obtained and the model was not called. */
    static final String NO_DATA = "no_data";
    /**
     * The turn has no answer: the synthesis held none, or no contribution had a finding. Also the
     * {@code metadata.outcome} of every answer message that is not an answer.
     */
    static final String NO_ANSWER = "no_answer";

    /** No accelerator could run the models, so the answer only says why. */
    static final String CAPACITY = "capacity";
    /** Every agent failed for one infrastructure cause, so the answer only names it. */
    static final String INFRASTRUCTURE = "infrastructure";

    /** True for a synthesis_done outcome whose text says there is no answer. */
    static boolean isUnanswered(String outcome) {
        return NO_ANSWER.equals(outcome) || NO_DATA.equals(outcome)
                || CAPACITY.equals(outcome) || INFRASTRUCTURE.equals(outcome);
    }

    // --- values of cause ---
    static final String CAUSE_REPORTED = "reported";
    static final String CAUSE_TIMEOUT = "evaluation_timeout";

    // --- signal names ---
    static final String AGREE = "agree";
    static final String CONCERN = "concern";
    static final String BLOCK = "block";
    static final String STAND_ASIDE = "stand_aside";
    static final String TRIAGING = "triaging";
    static final String EVALUATING = "evaluating";
    static final String WAITING = "waiting";
    static final String WAKING = "waking";
    static final String READY = "ready";
    static final String FAILURE = "failure";

    /**
     * The name a message type is recorded under: the {@code contribution} and
     * {@code decline} aliases fold into {@code agree} and {@code stand_aside}. A message
     * type absent here (a heartbeat, an advisory) is not recorded.
     */
    private static final Map<String, String> RECORDED = Map.of(
            TRIAGING, TRIAGING, EVALUATING, EVALUATING, WAITING, WAITING,
            AGREE, AGREE, "contribution", AGREE,
            CONCERN, CONCERN, BLOCK, BLOCK,
            STAND_ASIDE, STAND_ASIDE, "decline", STAND_ASIDE);

    /** The recorded signals that end an agent's turn (a failure does too, as its own event). */
    private static final Set<String> TERMINAL = Set.of(AGREE, CONCERN, BLOCK, STAND_ASIDE);

    private CoordinatorWire() {
    }

    /** The recorded name of {@code messageType}, or null when it is not a signal the log records. */
    static String signalFor(String messageType) {
        return RECORDED.get(messageType);
    }

    /** True for a recorded signal that ends an agent's turn. */
    static boolean isTerminal(String signal) {
        return TERMINAL.contains(signal);
    }
}
