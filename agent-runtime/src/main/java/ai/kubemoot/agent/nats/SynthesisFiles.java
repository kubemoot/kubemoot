package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.chat.CallManifest;
import ai.kubemoot.agent.prompt.PromptFiles;

/**
 * The rules the synthesizer follows for a thread whose contributions describe stored files. The
 * synthesizer sees the discussion only: what an agent stated from a file is a fact, and a file
 * nobody stated anything from is data that existed and is unknown. The rules are the prompt file
 * synthesis-files.md, not Java text.
 */
final class SynthesisFiles {

    private static final String FILE = "synthesis-files.md";

    private SynthesisFiles() {}

    /**
     * The rules, followed by a blank line, when {@code thread} holds file descriptions or lines for
     * unread results ({@link UnreadResults}); otherwise empty.
     */
    static String rulesFor(String thread) {
        boolean described = thread != null
                && (CallManifest.CALL_PREFIXES.stream().anyMatch(thread::contains)
                        || thread.contains(CallManifest.NOT_STORED_PREFIX)
                        || UnreadResults.line().matcher(thread).find());
        return described ? PromptFiles.text(FILE) + "\n\n" : "";
    }
}
