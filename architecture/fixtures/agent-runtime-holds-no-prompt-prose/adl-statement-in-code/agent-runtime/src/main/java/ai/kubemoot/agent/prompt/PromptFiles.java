package ai.kubemoot.agent.prompt;

public final class PromptFiles {
    private PromptFiles() {
    }

    public static String text(String file) {
        throw new PromptFileException("prompt file " + file + " is missing");
    }
}
