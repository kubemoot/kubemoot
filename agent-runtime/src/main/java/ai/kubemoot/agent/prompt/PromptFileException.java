package ai.kubemoot.agent.prompt;

/**
 * A prompt file the runtime needs cannot be read. It is never answered with built-in text: the
 * turn fails with this reason, which names the file and where it was looked for.
 */
public final class PromptFileException extends IllegalStateException {

    public PromptFileException(String message) {
        super(message);
    }

    public PromptFileException(String message, Throwable cause) {
        super(message, cause);
    }
}
