package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.prompt.PromptFiles;

final class RatifyText {
    static final String RATIFY_MARKER = "[RATIFY]";
    static final String VERDICTS = "AGREE, CONCERN or BLOCK";
    static final String SIZE_LABEL = "Size: ";

    static String ratifierInstruction(boolean promptHasModule) {
        return promptHasModule ? RATIFY_MARKER : PromptFiles.text("ratify.md");
    }
}
