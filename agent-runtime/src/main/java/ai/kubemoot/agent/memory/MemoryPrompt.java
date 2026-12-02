package ai.kubemoot.agent.memory;

/**
 * The words crew memory adds to a system prompt: the headings, what each scope is (the Moot's, the
 * crew's, the person's), and one fact per line.
 */
final class MemoryPrompt {

    private static final String HEADING_MOOT = "## Shared Moot Memory\n";
    private static final String HEADING_CREW = "## Crew Working Memory\n";
    private static final String HEADING_PERSON = "## Facts About The Person Asking\n";
    private static final String INTRO_MOOT =
            "Facts every crew of this Moot shares, kept from crews that finished their work. "
                    + "Re-verify a fact that looks stale.\n";
    private static final String INTRO_CREW = "Facts the crew learned in earlier work. Re-verify a fact that looks stale.\n";
    private static final String INTRO_PERSON =
            "What this person told the crew earlier. It is shown only in their own conversations.\n";

    private MemoryPrompt() {
    }

    /** The heading and one-line introduction of a scope's section. */
    static String sectionHead(Scope scope) {
        return switch (scope) {
            case MOOT -> HEADING_MOOT + INTRO_MOOT;
            case CREW -> HEADING_CREW + INTRO_CREW;
            case PERSON -> HEADING_PERSON + INTRO_PERSON;
        };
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
            return "This crew does not keep facts about people.";
        }
        if (!hasPerson) {
            return "This conversation has no verified person, so facts about the person asking are not kept.";
        }
        return "A REMEMBER: line keeps a fact about the cluster or domain for every asker, in this crew's memory. "
                + "A REMEMBER_PERSON: line keeps a fact about the person asking, shown only to them.";
    }
}
