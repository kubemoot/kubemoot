package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.prompt.PromptFiles;

final class RatifyText {
    static final String RATIFY_MARKER = "[RATIFY]";

    static String ratifierInstruction(boolean promptHasModule) {
        return promptHasModule ? RATIFY_MARKER : PromptFiles.text("ratify.md");
    }
}
