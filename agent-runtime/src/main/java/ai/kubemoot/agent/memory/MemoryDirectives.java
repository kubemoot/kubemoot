package ai.kubemoot.agent.memory;

import java.util.ArrayList;
import java.util.List;

/**
 * The grammar of the memory directives an agent writes: {@code REMEMBER: topic | key | value} for
 * a fact about the cluster or domain, {@code REMEMBER_PERSON: topic | key | value} for a fact about
 * the person asking. One grammar for both memory implementations.
 */
final class MemoryDirectives {

    private static final String CREW_PREFIX = "REMEMBER:";
    private static final String PERSON_PREFIX = "REMEMBER_PERSON:";

    private MemoryDirectives() {
    }

    /** One directive: a fact about the crew's domain, or about the person asking. */
    record Directive(boolean person, String topic, String key, String value) {
    }

    static boolean hasDirective(String text) {
        return text != null && (text.contains("REMEMBER:") || text.contains("REMEMBER_PERSON:"));
    }

    /**
     * The directives in the text, the crew's before the person's, each in the order written. The text is
     * a model's output, so it is read line by line with no regular expression: a line is a directive when,
     * after leading white space, it starts with {@code REMEMBER:} or {@code REMEMBER_PERSON:} and holds a
     * topic, a key and a value split by the first two bars (the value may hold more bars).
     */
    static List<Directive> parse(String text) {
        List<Directive> out = new ArrayList<>();
        if (!hasDirective(text)) {
            return out;
        }
        List<Directive> people = new ArrayList<>();
        for (String line : text.split("\\n", -1)) {
            Directive d = directiveOf(line);
            if (d != null) {
                (d.person() ? people : out).add(d);
            }
        }
        out.addAll(people);
        return out;
    }

    /** The directive a line holds, or null when it holds none. */
    private static Directive directiveOf(String line) {
        String s = line.stripLeading();
        boolean person = s.startsWith(PERSON_PREFIX);
        if (!person && !s.startsWith(CREW_PREFIX)) {
            return null;
        }
        String rest = s.substring((person ? PERSON_PREFIX : CREW_PREFIX).length());
        int first = rest.indexOf('|');
        int second = first < 0 ? -1 : rest.indexOf('|', first + 1);
        if (second < 0) {
            return null;
        }
        String topic = rest.substring(0, first).strip();
        String key = rest.substring(first + 1, second).strip();
        String value = rest.substring(second + 1).strip();
        return topic.isEmpty() || key.isEmpty() || value.isEmpty() ? null : new Directive(person, topic, key, value);
    }

    /**
     * The text without its directive lines. A directive line leaves one empty line, and the blank lines
     * just before it go with it, so a removed line never stacks blank lines.
     */
    static String strip(String response) {
        if (response == null || response.isEmpty() || !hasDirective(response)) {
            return response;
        }
        List<String> kept = new ArrayList<>();
        for (String line : response.split("\\n", -1)) {
            if (directiveOf(line) == null) {
                kept.add(line);
                continue;
            }
            while (!kept.isEmpty() && kept.get(kept.size() - 1).isBlank()) {
                kept.remove(kept.size() - 1);
            }
            kept.add("");
        }
        return String.join("\n", kept).strip();
    }
}
