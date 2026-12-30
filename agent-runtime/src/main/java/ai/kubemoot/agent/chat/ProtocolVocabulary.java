package ai.kubemoot.agent.chat;

import java.util.Locale;
import java.util.Set;
import java.util.stream.Collectors;
import java.util.stream.Stream;

/**
 * The words a bracket tag of the table may be named with, in one place. Two sets, each held to the
 * code that defines it by ProtocolVocabularyTest: the tag names the runtime writes into the table,
 * and the names of the discussion's phases, signals and message kinds in the bus contract.
 * A bracketed word outside them is part of what somebody wrote, never protocol.
 */
final class ProtocolVocabulary {

    /** Tag names the runtime writes: the call lines, the result blocks and the thread labels. */
    static final Set<String> TABLE_TAGS = Set.of(
            "ADVISORY READY", "ANSWER FROM ANOTHER CREW", "CALL", "CAPABILITY GAP", "CATALOG", "CATALOG-CALL",
            "CLAIMS", "CLAIMS CHECKED", "DRAFT", "EARLIER FINDING", "EMPTY RESULT", "END CLAIMS CHECKED",
            "END RESULT", "END STORED RESULT", "FACILITATOR FOLLOW-UP", "FAILED RESULT", "GROUP", "INDEX DOCS",
            "JIT", "LABEL", "NO CALL", "NOT STORED", "NOTICE FROM KUBEMOOT", "OBJECTIONS", "ONBOARD", "OUTPUT",
            "PROPOSAL", "RATIFY", "READING", "RE-ENGAGED", "RECHECK", "RECHECK ANSWERED", "RESPONSE", "RESULT",
            "REVIEW READY", "STAND ASIDE", "STORED RESULT", "TOOL GAP", "USER QUESTION", "USER REPLY",
            "WORKING", "WORKSPACE");

    /** The kinds of the coordinator log, each a subject and what happened to it. */
    static final Set<String> LOG_KINDS = Set.of(
            "thread_opened", "phase_entered", "subcommittee_convened", "evaluation_started", "review_started",
            "signal_applied", "failure_recorded", "settled", "synthesis_started", "synthesis_done",
            "thread_reopened", "thread_closed", "coordinator_resumed", "question_asked", "question_answered",
            "reading_decided", "reading_sent", "briefed_again");

    /** The message kinds, the signals and the phases. */
    static final Set<String> STEP_NAMES = Set.of(
            "thread_start", "advisory", "advisory_ready", "triage_result", "subcommittee", "review_ready", "draft",
            "gap_detected", "synthesis", "thread_close", "waking", "ready", "triaging", "evaluating", "waiting",
            "heartbeat", "agree", "concern", "block", "stand_aside", "failure", "proposal", "reply", "reminder",
            "notice", "thread_pause", "thread_resume", "stop_requested", "question", "question_asked",
            "question_answered", "reading_task", "second_brief", "signal", "peer_answer", "tool_gap", "no_data",
            "submitted", "review", "paused", "synthesizing", "ratify", "closed");

    private static final int MIN_STEM = 4;

    private static final Set<String> NAMES = Stream.of(TABLE_TAGS, STEP_NAMES, LOG_KINDS)
            .flatMap(Set::stream).map(ProtocolVocabulary::asTag).collect(Collectors.toUnmodifiableSet());

    /** The log kind that names the one step no message kind, signal or phase is named after: convening. */
    private static final String CONVENING = "subcommittee_convened";

    /** The stems of the one-word names and of convening, such as SYNTHESIZ and CONVEN. */
    private static final Set<String> STEMS = Stream.concat(
                    NAMES.stream().filter(name -> name.indexOf(' ') < 0),
                    Stream.of(asTag(CONVENING.substring(CONVENING.indexOf('_') + 1))))
            .map(ProtocolVocabulary::stem).collect(Collectors.toUnmodifiableSet());

    private ProtocolVocabulary() {}

    /** True when {@code tag}, the uppercase name of a bracket tag, is one of the table's own. */
    static boolean names(String tag) {
        String name = asTag(tag);
        if (name.indexOf(' ') >= 0 || TABLE_TAGS.contains(name)) {
            return NAMES.contains(name);
        }
        return !saysAState(name) && (NAMES.contains(name) || STEMS.contains(stem(name)));
    }

    /**
     * True for a word that reports how something stands, such as CLOSED, WAITING or READY: alone in
     * brackets it is what somebody answered, not a step somebody is asked to take.
     */
    private static boolean saysAState(String word) {
        return word.endsWith("ED") || word.endsWith("ING") || "READY".equals(word);
    }

    private static String asTag(String name) {
        return name.toUpperCase(Locale.ROOT).replace('_', ' ');
    }

    /** The word without its inflection, so SYNTHESIZE and SYNTHESIZING are one step. */
    private static String stem(String word) {
        for (String suffix : new String[] {"ING", "ED", "E"}) {
            if (word.endsWith(suffix) && word.length() - suffix.length() >= MIN_STEM) {
                return word.substring(0, word.length() - suffix.length());
            }
        }
        return word;
    }
}
