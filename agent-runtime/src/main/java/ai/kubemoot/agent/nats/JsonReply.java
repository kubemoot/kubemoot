package ai.kubemoot.agent.nats;

import com.fasterxml.jackson.core.JsonProcessingException;
import com.fasterxml.jackson.databind.ObjectMapper;

/**
 * The JSON text of a model's reply to a call that asks for one JSON object. Every such coordinator
 * call reads its reply through here: a code fence is stripped, and when the reply opens with prose
 * the object is taken from where it starts. A reply that holds no object is returned as it is, so
 * the caller's parse fails as it would have.
 */
final class JsonReply {

    /** The most opening braces tried, so a long reply full of braces costs a bounded search. */
    static final int MAX_STARTS = 32;
    private static final ObjectMapper MAPPER = new ObjectMapper();

    private JsonReply() {
    }

    static String body(String raw) {
        String text = DiscussionOrchestrator.stripCodeFence(raw);
        if (text.startsWith("{") || text.startsWith("[")) {
            return text;
        }
        int at = text.indexOf('{');
        for (int tried = 0; at >= 0 && tried < MAX_STARTS; tried++, at = text.indexOf('{', at + 1)) {
            String candidate = text.substring(at);
            if (opensObject(candidate)) {
                return candidate;
            }
        }
        return text;
    }

    /** True when {@code text} begins with a whole JSON object; what follows it is not looked at. */
    private static boolean opensObject(String text) {
        try {
            return MAPPER.readTree(text).isObject();
        } catch (JsonProcessingException e) {
            return false;
        }
    }
}
