package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.prompt.PromptFiles;

final class RatifyText {
    static final String RATIFY_MARKER = "[RATIFY]";
    static final String WHERE = "Your namespace is the one this crew runs in.";

    static String ratifierInstruction(boolean promptHasModule) {
        return promptHasModule ? RATIFY_MARKER : PromptFiles.text("ratify.md");
    }
}
