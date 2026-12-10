package ai.kubemoot.agent.requester;

import com.fasterxml.jackson.databind.JsonNode;

import java.util.LinkedHashMap;
import java.util.Map;
import java.util.Optional;
import java.util.regex.Pattern;

/**
 * Who asked, as a door of the crew verified it: kind, issuer, a pseudonymous id and an optional
 * label, and, for a person, the door's signed assertion of who the turn is for, and, for the
 * namespace's fitness runner, the trial the turn belongs to. The coordinator
 * copies it from the request onto thread_start; this runtime only reads it there and forwards the
 * assertion, unchanged, to the Moot store (it cannot make one: it holds no key). It scopes tool calls and enters a prompt only when the crew exposes the caller (see
 * {@link TurnContext#callerSentence}). A value that is not well formed reads as absent.
 */
public record Principal(String kind, String issuer, String id, String displayName, String assertion,
                        String trial) {

    /** A principal with no assertion: a caller that is not a person, or a door that signs none. */
    public Principal(String kind, String issuer, String id, String displayName) {
        this(kind, issuer, id, displayName, null, null);
    }

    /** A principal that belongs to no fitness trial. */
    public Principal(String kind, String issuer, String id, String displayName, String assertion) {
        this(kind, issuer, id, displayName, assertion, null);
    }

    /** The key under which the principal rides on a request and in a thread_start message's metadata. */
    public static final String METADATA_KEY = "principal";
    public static final String FIELD_KIND = "kind";
    public static final String FIELD_ISSUER = "issuer";
    public static final String FIELD_ID = "id";
    public static final String FIELD_DISPLAY_NAME = "displayName";
    public static final String FIELD_ASSERTION = "assertion";
    public static final String FIELD_TRIAL = "trial";
    /** The kind of a caller no door verified. */
    public static final String KIND_ANONYMOUS = "anonymous";

    /** The longest value of any field; a keyed hash in hex is 64 characters. */
    static final int MAX_FIELD_CHARS = 256;

    /** The longest assertion: a compact ES256 token of a few hundred characters. */
    static final int MAX_ASSERTION_CHARS = 2048;

    /** A trial is a CrewFitness name: a DNS subdomain. */
    private static final Pattern TRIAL_NAME = Pattern.compile("[a-z0-9]([-a-z0-9.]{0,251}[a-z0-9])?");

    private static final Pattern PRINTABLE = Pattern.compile("[\\x21-\\x7e]+");
    private static final Pattern TOKEN = Pattern.compile("[A-Za-z0-9_-]+\\.[A-Za-z0-9_-]+\\.[A-Za-z0-9_-]+");

    /** The principal in a JSON object, or empty for anything that is not a well-formed one. */
    public static Optional<Principal> fromJson(JsonNode node) {
        if (node == null || !node.isObject()) {
            return Optional.empty();
        }
        String kind = text(node, FIELD_KIND);
        String issuer = text(node, FIELD_ISSUER);
        String id = text(node, FIELD_ID);
        String name = text(node, FIELD_DISPLAY_NAME);
        if (kind == null || malformed(node, FIELD_ISSUER, issuer) || malformed(node, FIELD_ID, id)) {
            return Optional.empty();
        }
        return Optional.of(new Principal(kind, issuer, id, name, assertion(node), trial(node)));
    }

    /** True when the object names the field but its value is not usable, so the whole principal is refused. */
    private static boolean malformed(JsonNode node, String field, String value) {
        return value == null && node.has(field) && !node.get(field).isNull();
    }

    /** The fields as the bus carries them. */
    public Map<String, Object> toBusMetadata() {
        var fields = new LinkedHashMap<String, Object>();
        fields.put(FIELD_KIND, kind);
        putIfPresent(fields, FIELD_ISSUER, issuer);
        putIfPresent(fields, FIELD_ID, id);
        putIfPresent(fields, FIELD_DISPLAY_NAME, displayName);
        putIfPresent(fields, FIELD_ASSERTION, assertion);
        putIfPresent(fields, FIELD_TRIAL, trial);
        return fields;
    }

    /**
     * The assertion when it is shaped like a compact token, otherwise null: a malformed one is
     * dropped, never repaired, and the principal stays usable without person memory.
     */
    private static String assertion(JsonNode node) {
        JsonNode value = node.get(FIELD_ASSERTION);
        if (value == null || !value.isTextual()) {
            return null;
        }
        String text = value.asText();
        return text.length() <= MAX_ASSERTION_CHARS && TOKEN.matcher(text).matches() ? text : null;
    }

    /**
     * The trial when it is shaped like a CrewFitness name, otherwise null: a malformed one is dropped,
     * never repaired, and the turn then reads and writes the crew's own memory as any other.
     */
    private static String trial(JsonNode node) {
        JsonNode value = node.get(FIELD_TRIAL);
        if (value == null || !value.isTextual()) {
            return null;
        }
        String text = value.asText();
        return TRIAL_NAME.matcher(text).matches() ? text : null;
    }

    /** The id is pseudonymous, but it names a person's conversations: keep it out of default logs. */
    @Override
    public String toString() {
        return "Principal[kind=" + kind + ", issuer=" + issuer + "]";
    }

    private static void putIfPresent(Map<String, Object> fields, String key, String value) {
        if (value != null) {
            fields.put(key, value);
        }
    }

    private static String text(JsonNode node, String field) {
        JsonNode value = node.get(field);
        if (value == null || !value.isTextual()) {
            return null;
        }
        String text = value.asText();
        boolean ok = text.length() <= MAX_FIELD_CHARS && PRINTABLE.matcher(text).matches();
        return ok ? text : null;
    }
}
