package ai.kubemoot.agent.nats;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;

import java.io.IOException;
import java.util.regex.Pattern;

/**
 * The JSON text of a model's reply to a call that asks for one JSON object. Every such coordinator
 * call reads its reply through here. A code fence is stripped, and a reply that then opens with
 * <code>{</code> or <code>[</code> is taken as it is. In any other reply the answer follows the
 * prose, so the last complete top-level object is taken. A brace pair that holds no quote and no
 * brace is prose. Any other brace that does not begin a whole object is a broken or cut off reply:
 * nothing inside it is taken, the text is returned as it is, and the caller's parse fails.
 */
final class JsonReply {

    /** The most opening braces tried, so a long reply full of braces costs a bounded search. */
    static final int MAX_STARTS = 32;
    private static final Pattern PROSE_BRACES = Pattern.compile("\\{[^{}\"]*+\\}");
    private static final ObjectMapper MAPPER = new ObjectMapper();

    private JsonReply() {
    }

    static String body(String raw) {
        String text = DiscussionOrchestrator.stripCodeFence(raw);
        if (text.startsWith("{") || text.startsWith("[")) {
            return text;
        }
        int last = lastObject(text);
        return last < 0 ? text : text.substring(last);
    }

    /** Where the last top-level object starts, or -1 when there is none or a broken one is met. */
    private static int lastObject(String text) {
        var prose = PROSE_BRACES.matcher(text);
        int last = -1;
        int at = text.indexOf('{');
        for (int tried = 0; at >= 0; tried++) {
            int end = tried < MAX_STARTS ? endOfObject(text, at) : -1;
            if (end >= 0) {
                last = at;
            } else if (tried < MAX_STARTS && prose.region(at, text.length()).lookingAt()) {
                end = prose.end();
            } else {
                return -1;
            }
            at = text.indexOf('{', end);
        }
        return last;
    }

    /** The index after the whole JSON object that begins at {@code at}, or -1 when none does. */
    private static int endOfObject(String text, int at) {
        try (var parser = MAPPER.createParser(text.substring(at))) {
            JsonNode node = MAPPER.readTree(parser);
            return node.isObject() ? at + (int) parser.currentLocation().getCharOffset() : -1;
        } catch (IOException e) {
            return -1;
        }
    }
}
