package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.chat.CallManifest;
import ai.kubemoot.agent.chat.ProtocolText;
import java.util.List;
import java.util.Set;
import java.util.regex.Matcher;
import java.util.regex.Pattern;

/**
 * Whether a discussion holds any facts, and the answer given when tools ran and it holds none.
 *
 * <p>A fact is text an agent stated or a tool result an agent posted whole. The descriptions of
 * stored files ({@link CallManifest}), the error text of a failed call, the protocol words,
 * table-protocol lines ({@link ProtocolText}) and the signals that carry no text (stand-aside,
 * failure, an empty agree) are not facts. A contribution whose author wrote nothing beyond those
 * responded without findings, whatever results it posted. When tools
 * ran (some contribution describes files) and nothing else was posted, the synthesizer would have
 * nothing to answer from and would invent. When a successful result was stored, the coordinator
 * reads it first ({@link StoredResults}); when none can be read it answers without the model: what
 * was asked and that it could not be checked, in the asker's terms.
 */
final class DiscussionFacts {

    /** One message of the thread: who sent it, its type and its text. */
    record Message(String agent, String type, String content) {}

    /** The message types whose text can hold facts; the others (advisory, stand_aside, failure, the coordinator's own) cannot. */
    private static final Set<String> STATEMENT_TYPES = Set.of("agree", "contribution", "proposal", "concern", "block");

    /** A peer crew's answer and a declared verdict: each is a finding of its own, whatever its text. */
    private static final Set<String> OTHER_FINDING_TYPES = Set.of(SignalVerdicts.MSG_DECLARED, DiscussionOrchestrator.MSG_PEER_ANSWER);

    /** Words that are protocol and say nothing about the world. */
    private static final Pattern PROTOCOL_WORDS = Pattern.compile("\\b(?:NOTHING_TO_ADD|NO_DATA)\\b");

    private static final int QUESTION_CHARS = 500;

    private DiscussionFacts() {}

    /** True when some agent's contribution describes the files of tool calls (they ran, stored or not). */
    static boolean toolsRan(List<Message> thread) {
        return statements(thread).anyMatch(m -> CallManifest.CALL_PREFIXES.stream().anyMatch(m.content()::contains)
                || m.content().contains(CallManifest.NOT_STORED_PREFIX));
    }

    /** True when any contribution holds text beyond file descriptions, failed-call text and protocol words, or a posted result. */
    static boolean holdsFacts(List<Message> thread) {
        return statements(thread).anyMatch(m -> holdsFacts(m.content()));
    }

    /** True when tools ran and the discussion holds no fact: the case answered without the model. */
    static boolean noData(List<Message> thread) {
        return toolsRan(thread) && !holdsFacts(thread);
    }

    private static java.util.stream.Stream<Message> statements(List<Message> thread) {
        return thread.stream().filter(m -> STATEMENT_TYPES.contains(m.type()) && m.content() != null);
    }

    private static boolean holdsFacts(String content) {
        Matcher result = CallManifest.RESULT_BLOCK.matcher(content);
        while (result.find()) {
            if (!result.group(1).isBlank()) {
                return true;
            }
        }
        return wroteFindings(content);
    }

    /** True when the contribution's author wrote something beyond the runtime's own lines and protocol. */
    static boolean wroteFindings(String content) {
        return content != null && !ProtocolText.isNoAnswer(ownText(content));
    }

    /**
     * True for a contribution that holds only tool calls written out as text, judged as it was
     * received: it reads no prompt file, so it can run where a message arrives.
     */
    static boolean heldOnlyToolCallMarkup(String type, String content) {
        return STATEMENT_TYPES.contains(type) && ProtocolText.isOnlyToolCallMarkup(content);
    }

    /** True for a contribution whose author wrote nothing of their own. */
    static boolean respondedWithoutFindings(String type, String content) {
        return STATEMENT_TYPES.contains(type) && !wroteFindings(content);
    }

    /**
     * True when the thread holds a contribution and none of them holds a fact or a verdict: there is
     * nothing for a synthesis to answer from. A thread with no contribution is not this case: the
     * synthesizer then answers from what it knows or says what could not be reached.
     */
    static boolean onlyWithoutFindings(List<Message> thread) {
        return statements(thread).findAny().isPresent()
                && !holdsFacts(thread)
                && thread.stream().noneMatch(m -> OTHER_FINDING_TYPES.contains(m.type()));
    }

    /** The contribution's own words: what is left after the descriptions, result blocks and protocol words are taken out. */
    static String ownText(String content) {
        String text = ManifestText.strip(content, true);
        text = CallManifest.omittedUnstoredLinePattern().matcher(CallManifest.omittedLinePattern().matcher(text).replaceAll("")).replaceAll("");
        return PROTOCOL_WORDS.matcher(text).replaceAll("").strip();
    }

    /**
     * The answer for a thread that holds no facts and has no stored result to show: what was asked
     * and why it could not be checked, as {@code why} says. It speaks to the asker, so it names no
     * agent, tool, key or count of calls. A failed lookup is never reported as an empty result.
     */
    static String noDataAnswer(String question, StoredResults.Status why) {
        var out = new StringBuilder("I could not get the data needed to answer this question, so I have no answer to give.\n\n");
        out.append(asked(question));
        return out.append(switch (why) {
            case UNREADABLE -> "Some lookups returned results, but they could not be read here, so nothing from them is reported.";
            case NO_ROOM -> "Some lookups returned results, but they were too large to show here, so nothing from them is reported.";
            default -> "No lookup this needed returned a result that could be checked.";
        }).append(" A lookup that failed says nothing about what exists, so no item is reported as missing or as zero.")
                .toString();
    }

    /**
     * The answer for a turn that produced none: what was asked and a way around it. It speaks to the
     * asker, so it names no agent, tool, key or signal.
     */
    static String noAnswerText(String question) {
        return "I could not write an answer to this question, so I have no answer to give.\n\n"
                + asked(question) // person-facing
                + "Ask a narrower question, for example about one item or one area, or ask again."; // person-facing
    }

    private static String asked(String question) {
        return "You asked: " + (question == null || question.isBlank() ? "(not recorded)" // person-facing
                : cut(oneLine(question), QUESTION_CHARS)) + "\n\n";
    }

    private static String oneLine(String text) {
        return text == null ? "" : text.replaceAll("\\s+", " ").strip();
    }

    private static String cut(String text, int max) {
        return text.length() <= max ? text : text.substring(0, max) + "...";
    }
}
