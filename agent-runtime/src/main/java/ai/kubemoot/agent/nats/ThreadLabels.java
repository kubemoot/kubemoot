package ai.kubemoot.agent.nats;

import java.util.ArrayList;
import java.util.Collection;
import java.util.HashSet;
import java.util.Map;
import java.util.Set;
import java.util.regex.Pattern;
import java.util.stream.Collectors;
import java.util.stream.Stream;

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
    private static final Map<String, String> AUTHORED = Map.ofEntries(
            Map.entry(DiscussionOrchestrator.MSG_ADVISORY, "ADVISORY"),
            Map.entry(DiscussionOrchestrator.MSG_AGREE, "RESPONSE"),
            Map.entry(DiscussionOrchestrator.MSG_CONTRIBUTION, "RESPONSE"),
            Map.entry(DiscussionOrchestrator.MSG_CONCERN, "CONCERN"),
            Map.entry(DiscussionOrchestrator.MSG_BLOCK, DiscussionOrchestrator.LABEL_BLOCK),
            Map.entry(DiscussionOrchestrator.MSG_STAND_ASIDE, "STAND ASIDE"),
            Map.entry(DiscussionOrchestrator.MSG_DECLINE, "STAND ASIDE"),
            Map.entry(DiscussionOrchestrator.MSG_FAILURE, DiscussionOrchestrator.LABEL_FAILURE),
            Map.entry("proposal", "PROPOSAL"),
            Map.entry(SignalVerdicts.MSG_QUESTION, "QUESTION"));

    private static final String FROM = " from ";
    private static final String EARLIER = "EARLIER FINDING";
    private static final String REPLACED = ", replaced by its recheck below";

    private ThreadLabels() {}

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

    /** "[LABEL from agent]". */
    static String authored(String label, String agentName) {
        return "[" + label + FROM + agentName + "]";
    }

    /** Whose labels a thread's answer can hold: its agents and the types of its messages. */
    record Speakers(Set<String> agents, Set<String> types) {
        static final Speakers NONE = new Speakers(Set.of(), Set.of());

        /** These speakers with {@code more} agents. */
        Speakers and(Collection<String> more) {
            var all = new HashSet<>(agents);
            all.addAll(more);
            return new Speakers(all, types);
        }
    }

    /**
     * The labels as the runtime writes them, each at the start of a line. A fixed label and the
     * lines for a replaced finding or another crew's answer are whole lines. An authored label may
     * have text after it (an agent's finding copied onto its label's line), names an agent of the
     * thread, and is not the text of a markdown link.
     */
    static Pattern pattern(Speakers speakers) {
        var whole = new ArrayList<>(FIXED.values().stream().map(Pattern::quote).sorted().toList());
        whole.add(Pattern.quote(PeerAnswerLabel.coordinator()));
        var lines = new ArrayList<String>();
        if (!speakers.agents().isEmpty()) {
            String agent = "(?:" + alternatives(speakers.agents().stream()) + ")";
            whole.add("\\[" + EARLIER + FROM + agent + Pattern.quote(REPLACED) + "\\]");
            String kind = "(?:" + alternatives(Stream.concat(AUTHORED.values().stream(),
                    speakers.types().stream().filter(t -> !FIXED.containsKey(t))
                            .map(t -> AUTHORED.getOrDefault(t, t.toUpperCase())))) + ")";
            lines.add("\\[" + kind + FROM + agent + "\\](?!\\()[ \\t]*+(?:\\r?\\n)?");
        }
        lines.add("(?:" + String.join("|", whole) + ")$(?:\\r?\\n)?");
        return Pattern.compile("(?m)^(?:" + String.join("|", lines) + ")");
    }

    private static String alternatives(Stream<String> words) {
        return words.distinct().sorted().map(Pattern::quote).collect(Collectors.joining("|"));
    }
}
