package ai.kubemoot.agent.memory;

import ai.kubemoot.agent.prompt.PromptFiles;

/**
 * What crew memory adds to a system prompt: the headings and what each scope is (the Moot's, the
 * crew's, the person's) come from the prompt file memory.md; the facts are one line each.
 */
final class MemoryPrompt {

    private static final String FILE = "memory.md";

    private MemoryPrompt() {
    }

    /** The heading and one-line introduction of a scope's section. */
    static String sectionHead(Scope scope) {
        return PromptFiles.section(FILE, scope.name().toLowerCase(java.util.Locale.ROOT)) + "\n";
    }

    /** The three memory scopes a prompt can show. */
    enum Scope { MOOT, CREW, PERSON }

    /** One fact: {@code - [topic] key = value}. */
    static String line(String topic, String key, String value) {
        return "- [" + topic + "] " + key + " = " + value + "\n";
    }

    /** What each scope is, as plain statements; which one applies depends on the crew and the turn. */
    static String scopeNote(boolean personScopeEnabled, boolean hasPerson) {
        if (!personScopeEnabled) {
            return PromptFiles.section(FILE, "no-person-scope");
        }
        if (!hasPerson) {
            return PromptFiles.section(FILE, "no-verified-person");
        }
        return PromptFiles.section(FILE, "remember");
    }
}
