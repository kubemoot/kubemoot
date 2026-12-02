package ai.kubemoot.agent.memory;

import java.util.ArrayList;
import java.util.List;
import java.util.regex.Matcher;
import java.util.regex.Pattern;

/**
 * The grammar of the memory directives an agent writes: {@code REMEMBER: topic | key | value} for
 * a fact about the cluster or domain, {@code REMEMBER_PERSON: topic | key | value} for a fact about
 * the person asking. One grammar for both memory implementations.
 */
final class MemoryDirectives {

    /**
     * REMEMBER: &lt;topic&gt; | &lt;key&gt; | &lt;value&gt;. Topic and key are short identifiers; value
     * is free text. The same structured-output convention as TOOL_GAP: / NOTHING_TO_ADD.
     */
    static final Pattern REMEMBER_LINE =
            Pattern.compile("(?m)^\\s*REMEMBER:\\s*([^|]+?)\\s*\\|\\s*([^|]+?)\\s*\\|\\s*(.+?)\\s*$");

    /** REMEMBER_PERSON: &lt;topic&gt; | &lt;key&gt; | &lt;value&gt; keeps a fact about the person asking. */
    static final Pattern REMEMBER_PERSON_LINE =
            Pattern.compile("(?m)^\\s*REMEMBER_PERSON:\\s*([^|]+?)\\s*\\|\\s*([^|]+?)\\s*\\|\\s*(.+?)\\s*$");

    private MemoryDirectives() {
    }

    /** One directive: a fact about the crew's domain, or about the person asking. */
    record Directive(boolean person, String topic, String key, String value) {
    }

    static boolean hasDirective(String text) {
        return text != null && (text.contains("REMEMBER:") || text.contains("REMEMBER_PERSON:"));
    }

    /** The directives in the text, the crew's before the person's, each in the order written. */
    static List<Directive> parse(String text) {
        List<Directive> out = new ArrayList<>();
        if (!hasDirective(text)) {
            return out;
        }
        collect(REMEMBER_LINE.matcher(text), false, out);
        collect(REMEMBER_PERSON_LINE.matcher(text), true, out);
        return out;
    }

    private static void collect(Matcher m, boolean person, List<Directive> out) {
        while (m.find()) {
            out.add(new Directive(person, m.group(1), m.group(2), m.group(3)));
        }
    }

    /** The text without its directive lines. */
    static String strip(String response) {
        if (response == null || response.isEmpty() || !hasDirective(response)) {
            return response;
        }
        String crew = REMEMBER_LINE.matcher(response).replaceAll("");
        return REMEMBER_PERSON_LINE.matcher(crew).replaceAll("").strip();
    }
}
