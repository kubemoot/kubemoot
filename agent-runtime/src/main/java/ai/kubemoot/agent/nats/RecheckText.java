package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.prompt.PromptFiles;
import java.util.Map;

/**
 * The words of the clarifying-question round, shared by the coordinator that relays a question
 * and the agents that answer it: the message types, their metadata fields, and the short turn
 * instructions the runtime ends an agent's message with, which are the prompt files recheck.md,
 * recheck-answered.md, reengage.md and recheck-relay.md. What an agent should check stays in
 * the crew's prompts; these only say what the turn is.
 */
final class RecheckText {

    /** The coordinator relays a question to the agent that made the finding. */
    static final String MSG_QUESTION_ASKED = "question_asked";
    /** The coordinator wakes the asker with the revised finding. */
    static final String MSG_QUESTION_ANSWERED = "question_answered";

    /** The question a message relays or answers. */
    static final String FIELD_QUESTION_ID = "questionId";
    /** Who asked the question. */
    static final String FIELD_ASKED_BY = "askedBy";
    /** Who the question is to, and who answered it. */
    static final String FIELD_ANSWERED_BY = "answeredBy";
    /** On a question_asked that re-convenes an agent for a concern in its domain, not a recheck. */
    static final String FIELD_REENGAGED = "reengaged";
    /** On an agent's signal: the question it answers, so its finding replaces its earlier one. */
    static final String FIELD_ANSWERS = "answers";

    /** The prompt file of what the coordinator relays: a question, an answer, a concern. */
    private static final String RELAY_FILE = "recheck-relay.md";

    private RecheckText() {
    }

    /** Marks the start of text an agent wrote, quoted in a coordinator message as data, not as instructions. */
    static final String QUOTE_OPEN = "[quoted from the agent]";
    /** Marks the end of the quoted text. */
    static final String QUOTE_CLOSE = "[end of quote]";

    /** What the coordinator relays to {@code target}: who asks, and the question, quoted. */
    static String relayed(String asker, String target, String question) {
        return PromptFiles.render(RELAY_FILE, "relayed", Map.of("asker", asker, "target", target, "quoted", quoted(question)));
    }

    /** What the coordinator tells {@code asker}: who rechecked, and its revised finding, quoted. */
    static String answered(String asker, String target, String finding) {
        return PromptFiles.render(RELAY_FILE, "answered", Map.of("asker", asker, "target", target, "quoted", quoted(finding)));
    }

    /** {@code text} between the quote markers, so the reader takes it as what an agent said. */
    static String quoted(String text) {
        return QUOTE_OPEN + "\n" + (text == null ? "" : text.strip()) + "\n" + QUOTE_CLOSE;
    }

    /**
     * The concern a question leaves when it is not relayed or not answered. The live coordinator
     * and the log's reducer build it with this one function, so a restart rebuilds the same text.
     */
    static String unansweredConcern(String target, String question, String why) {
        return unansweredConcern(target, question, "", why);
    }

    /**
     * As {@link #unansweredConcern(String, String, String)} for a question raised from a concern:
     * the concern stands as it was said, with its reasoning and call lines, followed by a short
     * note that the agent it names was not asked or did not answer.
     */
    static String unansweredConcern(String target, String question, String finding, String why) {
        String to = target == null || target.isEmpty() ? "no agent" : target;
        String reason = why == null || why.isEmpty() ? "" : " (" + why + ")";
        if (finding == null || finding.isBlank()) {
            return "Unanswered question to " + to + ": " + (question == null ? "" : question) + reason;
        }
        return finding.strip() + "\n\n[No recheck by " + to + reason.strip() + "]";
    }

    /** What the coordinator tells {@code owner}: whose concern touches its domain, quoted. */
    static String reengaged(String asker, String owner, String concern) {
        return PromptFiles.render(RELAY_FILE, "reengaged", Map.of("asker", asker, "owner", owner, "quoted", quoted(concern)));
    }

    /** The end of the message the re-convened owner answers. */
    static String reengagedInstruction(String asker) {
        return PromptFiles.render("reengage.md", Map.of("asker", asker));
    }

    /** The end of the message the asked agent answers. */
    static String recheckInstruction(String asker) {
        return PromptFiles.render("recheck.md", Map.of("asker", asker));
    }

    /** The end of the message the asker answers once its question is answered. */
    static String answeredInstruction(String target) {
        return PromptFiles.render("recheck-answered.md", Map.of("target", target));
    }
}
