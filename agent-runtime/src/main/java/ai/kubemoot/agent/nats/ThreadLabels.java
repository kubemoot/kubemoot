package ai.kubemoot.agent.nats;

import java.util.Map;
import java.util.regex.Pattern;
import java.util.stream.Collectors;

/**
 * The labels of the coordinator's view of a thread, and their removal from a text: one definition,
 * so a label the runtime writes is a label the answer loses. DiscussionSubscriber.threadLabel labels
 * the same message types for an agent's view in its own format; a new message type gets a label in
 * both.
 */
final class ThreadLabels {

    /** Labels for message types that carry no author. */
    private static final Map<String, String> FIXED = Map.of(
            DiscussionOrchestrator.MSG_THREAD_START, "[USER QUESTION]",
            DiscussionOrchestrator.MSG_ADVISORY_READY, "[ADVISORY READY]",
            DiscussionOrchestrator.MSG_REVIEW_READY, "[REVIEW READY]",
            "reply", "[USER REPLY]",
            "follow_up", "[FACILITATOR FOLLOW-UP]",
            DegradedNotices.MSG_NOTICE, "[NOTICE FROM KUBEMOOT]",
            DiscussionOrchestrator.MSG_SYNTHESIS, "[SYNTHESIS]",
            RatifyText.MSG_DRAFT, "[DRAFT]");

    /** Labels for message types shown as "[LABEL from agent]". */
    private static final Map<String, String> AUTHORED = Map.of(
            DiscussionOrchestrator.MSG_ADVISORY, "ADVISORY",
            DiscussionOrchestrator.MSG_AGREE, "RESPONSE",
            DiscussionOrchestrator.MSG_CONTRIBUTION, "RESPONSE",
            DiscussionOrchestrator.MSG_CONCERN, "CONCERN",
            DiscussionOrchestrator.MSG_BLOCK, DiscussionOrchestrator.LABEL_BLOCK,
            DiscussionOrchestrator.MSG_STAND_ASIDE, "STAND ASIDE",
            DiscussionOrchestrator.MSG_DECLINE, "STAND ASIDE",
            "proposal", "PROPOSAL",
            SignalVerdicts.MSG_QUESTION, "QUESTION");

    private static final String FROM = " from ";
    private static final String EARLIER = "EARLIER FINDING";
    private static final String REPLACED = ", replaced by its recheck below";

    /**
     * A label with the space after it: an authored one anywhere, a fixed one only where it starts a
     * line. A bracket followed by "(" or ":" is a markdown link and stays.
     */
    private static final Pattern LABEL = Pattern.compile(
            "(?:\\[(?:" + alternatives(AUTHORED) + ")" + FROM + "[^\\]\\s,]++\\]"
                    + "|\\[" + EARLIER + FROM + "[^\\]\\s,]++" + Pattern.quote(REPLACED) + "\\]"
                    + "|" + Pattern.quote(PeerAnswerLabel.PREFIX) + "[^\\]]*+\\]"
                    + "|(?m:^)(?:" + FIXED.values().stream().map(Pattern::quote).collect(Collectors.joining("|")) + "))"
                    + "(?![(:])[ \\t]*+(?:\\r?\\n)?");

    private ThreadLabels() {}

    private static String alternatives(Map<String, String> labels) {
        return labels.values().stream().distinct().sorted().map(Pattern::quote).collect(Collectors.joining("|"));
    }

    /** The label of a message; a type with no label of its own shows upper-cased with the author. */
    static String of(String messageType, String agentName) {
        String fixed = FIXED.get(messageType);
        if (fixed != null) {
            return fixed;
        }
        return "[" + AUTHORED.getOrDefault(messageType, messageType.toUpperCase()) + FROM + agentName + "]";
    }

    /** The line that stands for a finding its author's recheck replaced. */
    static String earlierFinding(String agentName) {
        return "[" + EARLIER + FROM + agentName + REPLACED + "]";
    }

    /** {@code text} without the labels. */
    static String remove(String text) {
        return LABEL.matcher(text).replaceAll("");
    }
}
