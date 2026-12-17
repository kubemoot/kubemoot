package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.prompt.PromptFiles;

final class RatifyText {
    static final String RATIFY_MARKER = "[RATIFY]";
    static final String ASKED = "You asked a question the crew could not answer"; // person-facing

    static String ratifierInstruction(boolean promptHasModule) {
        if (promptHasModule && RATIFY_MARKER.isEmpty()) {
            throw new IllegalStateException("you cannot ratify with an empty marker, so the module is refused");
        }
        return promptHasModule ? RATIFY_MARKER : PromptFiles.text("ratify.md");
    }
}
