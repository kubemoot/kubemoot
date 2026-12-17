package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.prompt.PromptFiles;
import java.util.List;

/**
 * The protocol facts of ratification: message types, metadata fields and the marker. The words a
 * ratifier is asked, and the coordinator when it revises, are the prompt files ratify.md and
 * ratify-revision.md, which a crew may replace.
 */
final class RatifyText {

    /** The message type of the coordinator's draft. */
    static final String MSG_DRAFT = "draft";

    /** The metadata key a ratifier's signal carries: the round it answers. */
    static final String FIELD_RATIFIES = "ratifies";

    /** The metadata key that names a draft, on the draft and on every reply to it. */
    static final String FIELD_DRAFT_ID = "draftId";

    /** The marker that ends the message a ratifier is asked, and that its ratify-prompt module speaks to. */
    static final String RATIFY_MARKER = "[RATIFY]";

    /** The name of the PromptModule that carries the ratifier's instructions in a crew's chart. */
    static final String PROMPT_MODULE = "ratify-prompt";

    /** The line a composed {@value #PROMPT_MODULE} module opens with: what the runtime looks for in an agent's prompt. */
    static final String MODULE_SENTINEL = "DEFINE COMPONENT " + PROMPT_MODULE;

    /** The prompt file of what a ratifier is told when its crew ships no ratify-prompt module. */
    static final String INSTRUCTION_FILE = "ratify.md";

    /** The prompt file of the rules the coordinator follows when it revises. */
    static final String REVISION_FILE = "ratify-revision.md";

    private RatifyText() {}

    /**
     * What a ratifier is asked after the thread, which already ends with the draft: the marker
     * alone when its prompt carries the crew's {@value #PROMPT_MODULE} module (the crew's wording
     * governs), else the prompt file ratify.md.
     */
    static String ratifierInstruction(boolean promptHasModule) {
        return promptHasModule ? RATIFY_MARKER : PromptFiles.text(INSTRUCTION_FILE);
    }

    /** The coordinator's revision prompt: the evidence, the draft, and the objections to it. */
    static String revisionPrompt(String evidence, String draft, List<RatifyState.Verdict> objections) {
        StringBuilder out = new StringBuilder(evidence == null ? "" : evidence);
        out.append("\n\n[DRAFT]\n").append(draft).append("\n\n[OBJECTIONS]\n");
        objections.forEach(v -> out.append("- ").append(v.agent()).append(" (").append(v.kind().signal())
                .append("): ").append(v.text().isEmpty() ? "no reason given" : v.text()).append('\n'));
        return out.append('\n').append(PromptFiles.text(REVISION_FILE)).toString();
    }
}
