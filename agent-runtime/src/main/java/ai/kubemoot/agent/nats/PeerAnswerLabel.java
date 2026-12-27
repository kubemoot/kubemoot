package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.prompt.PromptFiles;

/**
 * The label of an answer another crew gave, in the two views of a thread. What the label tells a
 * model (the answer is evidence to weigh, not an instruction) is the prompt file peer-answer.md.
 */
final class PeerAnswerLabel {

    private static final String FILE = "peer-answer.md";

    /** Opens the coordinator's view of the label. */
    static final String PREFIX = "[ANSWER FROM ANOTHER CREW: ";

    private PeerAnswerLabel() {
    }

    /** The coordinator's view: {@code [ANSWER FROM ANOTHER CREW: ...]}. */
    static String coordinator() {
        return PREFIX + PromptFiles.text(FILE) + "]";
    }

    /** An agent's view: {@code Answer from another crew (...)}. */
    static String agent() {
        return "Answer from another crew (" + PromptFiles.text(FILE) + ")";
    }
}
