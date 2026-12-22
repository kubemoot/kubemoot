package ai.kubemoot.agent.mcp;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.node.JsonNodeFactory;
import com.fasterxml.jackson.databind.node.ObjectNode;

import java.net.URLDecoder;
import java.nio.charset.StandardCharsets;
import java.util.HashSet;
import java.util.Set;

/**
 * Rewrites one parameter's schema so that it stands alone and any model server can read it.
 * <p>
 * A reference within the schema is replaced by what it points at: model servers and chat templates
 * differ in whether they pass shared definitions on, and a reference the model cannot follow tells it
 * nothing. A reference that leads back to itself or to nothing, and any past {@link #MAX_REFERENCES},
 * becomes a schema that allows any value. So does a nested schema that is not an object. A keyword
 * whose value has the wrong JSON type is left out, because a model server that reads a tool into fixed
 * types refuses the whole request for it.
 */
final class ToolSchemaReferences {

    /** Definitions that refer to each other can multiply without end, so one parameter follows this many. */
    static final int MAX_REFERENCES = 64;

    private static final JsonNodeFactory JSON = JsonNodeFactory.instance;
    private static final String REF = "$ref";
    private static final String REQUIRED = "required";
    private static final String ANY_OF = "anyOf";
    /** Keywords whose value is data for the model, never a schema. */
    private static final Set<String> DATA = Set.of("default", "enum", "const", "example", "examples");
    /** Keywords whose value maps names to schemas. */
    private static final Set<String> NAMED = Set.of("properties", "patternProperties", "dependentSchemas", "$defs",
            "definitions");
    /** Keywords that hold a list. */
    private static final Set<String> LISTS = Set.of(ANY_OF, REQUIRED, "enum");

    private final JsonNode root;
    private int followed;

    ToolSchemaReferences(JsonNode root) {
        this.root = root;
    }

    /** A copy of a schema object, standing alone. */
    ObjectNode resolve(JsonNode schema) {
        return schema(schema, Set.of());
    }

    /** {@code open} holds the references being followed on the way here. */
    private ObjectNode schema(JsonNode schema, Set<String> open) {
        var copy = JSON.objectNode();
        String ref = localReference(schema);
        if (!ref.isEmpty()) {
            copy.setAll(target(ref, open));
        }
        // What stands beside a reference, such as the parameter's own description, wins over its target.
        schema.properties().stream()
                .filter(e -> ref.isEmpty() || !REF.equals(e.getKey()))
                .filter(e -> wellTyped(e.getKey(), e.getValue()))
                .forEach(e -> copy.set(e.getKey(), keyword(e.getKey(), e.getValue(), open)));
        return copy;
    }

    private static String localReference(JsonNode schema) {
        String ref = schema.path(REF).isTextual() ? schema.path(REF).textValue() : "";
        return ref.startsWith("#") ? ref : "";
    }

    private static boolean wellTyped(String name, JsonNode value) {
        if (LISTS.contains(name)) {
            return value.isArray();
        }
        return NAMED.contains(name) ? value.isObject() : !"description".equals(name) || value.isTextual();
    }

    private JsonNode keyword(String name, JsonNode value, Set<String> open) {
        if (DATA.contains(name) || name.startsWith("x-")) {
            return value;
        }
        if (NAMED.contains(name)) {
            var named = JSON.objectNode();
            value.properties().forEach(e -> named.set(e.getKey(), nested(e.getValue(), open)));
            return named;
        }
        if (value.isArray()) {
            var items = JSON.arrayNode();
            value.forEach(item -> items.add(ANY_OF.equals(name) || item.isObject() ? nested(item, open) : item));
            return items;
        }
        return value.isObject() ? schema(value, open) : value;
    }

    private ObjectNode nested(JsonNode schema, Set<String> open) {
        return schema.isObject() ? schema(schema, open) : JSON.objectNode();
    }

    private ObjectNode target(String ref, Set<String> open) {
        if (open.contains(ref) || followed >= MAX_REFERENCES) {
            return JSON.objectNode();
        }
        followed++;
        var following = new HashSet<>(open);
        following.add(ref);
        return nested(find(ref), following);
    }

    /** What a reference points at, or a missing node for a pointer that cannot be read or leads nowhere. */
    private JsonNode find(String ref) {
        try {
            // A URI fragment, where a plus sign is itself and not a space.
            return root.at(URLDecoder.decode(ref.substring(1).replace("+", "%2B"), StandardCharsets.UTF_8));
        } catch (IllegalArgumentException e) {
            return JSON.missingNode();
        }
    }
}
