package ai.kubemoot.agent.mcp;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import com.fasterxml.jackson.databind.node.ObjectNode;
import dev.langchain4j.model.chat.request.json.JsonObjectSchema;
import dev.langchain4j.model.chat.request.json.JsonRawSchema;
import dev.langchain4j.model.chat.request.json.JsonSchemaElement;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

import java.net.URLDecoder;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.HashSet;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.concurrent.ConcurrentHashMap;

/**
 * Turns an MCP tool's input schema into the parameters the model is told about. Each parameter's
 * schema is passed through as the tool server declared it, so the model knows the type it must send.
 * <p>
 * A reference inside the schema is replaced by what it points at: model servers and chat templates
 * differ in whether they pass shared definitions on, and a reference the model cannot follow tells it
 * nothing. A reference that leads back to itself, or to nothing, becomes a schema that allows any value.
 * So does a nested schema that is not an object, and a {@code required} that is not a list is left out:
 * a model server that reads a tool into fixed types refuses the whole request for either.
 */
final class McpToolSchema {

    private static final Logger log = LoggerFactory.getLogger(McpToolSchema.class);
    private static final ObjectMapper MAPPER = new ObjectMapper();
    private static final String REF = "$ref";
    private static final String PROPERTIES = "properties";
    private static final String REQUIRED = "required";
    private static final String ANY_OF = "anyOf";
    /** Keywords whose value is data for the model, never a schema. */
    private static final Set<String> DATA = Set.of("default", "enum", "const", "examples");
    /** The start of a reference within the same document: a JSON pointer in a URI fragment. */
    private static final String LOCAL_REF = "#/";
    /** The schema that allows any value: what is known of a parameter whose schema is not an object. */
    private static final String ANY_VALUE = "{}";

    /** The parameters already warned about, so a list read every turn warns once. */
    private final Set<String> warned = ConcurrentHashMap.newKeySet();

    /**
     * The parameters of {@code toolName}, or null when its input schema is absent, unreadable or
     * names no properties.
     */
    JsonObjectSchema parameters(String toolName, Object inputSchema) {
        if (inputSchema == null) {
            return null;
        }
        JsonNode schema = MAPPER.valueToTree(inputSchema);
        if (!schema.has(PROPERTIES)) {
            return null;
        }
        var builder = JsonObjectSchema.builder()
                .addProperties(elements(toolName, schema));
        var required = required(schema);
        if (!required.isEmpty()) {
            builder.required(required);
        }
        return builder.build();
    }

    private Map<String, JsonSchemaElement> elements(String toolName, JsonNode schema) {
        var elements = new LinkedHashMap<String, JsonSchemaElement>();
        schema.path(PROPERTIES).properties().forEach(e -> elements.put(e.getKey(),
                element(toolName, e.getKey(), resolved(e.getValue(), schema, Set.of()))));
        return elements;
    }

    private JsonSchemaElement element(String toolName, String name, JsonNode schema) {
        if (schema.isObject()) {
            return JsonRawSchema.from(schema.toString());
        }
        if (warned.add(toolName + '\u0000' + name)) {
            log.warn("Tool {} parameter {} has a schema that is not a JSON object; the model is told it takes any value",
                    toolName, name);
        }
        return JsonRawSchema.from(ANY_VALUE);
    }

    /** A copy of {@code node} with each local reference replaced by its target; {@code open} are those being followed. */
    private static JsonNode resolved(JsonNode node, JsonNode root, Set<String> open) {
        if (node.isArray()) {
            var items = MAPPER.createArrayNode();
            node.forEach(item -> items.add(resolved(item, root, open)));
            return items;
        }
        if (!node.isObject()) {
            return node;
        }
        var copy = MAPPER.createObjectNode();
        String ref = node.path(REF).isTextual() ? node.path(REF).textValue() : "";
        if (ref.startsWith(LOCAL_REF)) {
            copy.setAll(target(ref, root, open));
        }
        // What stands beside a reference, such as the parameter's own description, wins over its target.
        node.properties().stream()
                .filter(e -> !(ref.startsWith(LOCAL_REF) && REF.equals(e.getKey())))
                .filter(e -> !(REQUIRED.equals(e.getKey()) && !e.getValue().isArray()))
                .forEach(e -> copy.set(e.getKey(), keyword(e.getKey(), e.getValue(), root, open)));
        return copy;
    }

    /** The value of one schema keyword: named schemas, a list of schemas, plain data, or a schema itself. */
    private static JsonNode keyword(String name, JsonNode value, JsonNode root, Set<String> open) {
        if (DATA.contains(name)) {
            return value;
        }
        if (PROPERTIES.equals(name) && value.isObject()) {
            var named = MAPPER.createObjectNode();
            value.properties().forEach(e -> named.set(e.getKey(), nested(e.getValue(), root, open)));
            return named;
        }
        if (ANY_OF.equals(name) && value.isArray()) {
            var options = MAPPER.createArrayNode();
            value.forEach(option -> options.add(nested(option, root, open)));
            return options;
        }
        return resolved(value, root, open);
    }

    private static JsonNode nested(JsonNode schema, JsonNode root, Set<String> open) {
        return schema.isObject() ? resolved(schema, root, open) : MAPPER.createObjectNode();
    }

    private static ObjectNode target(String ref, JsonNode root, Set<String> open) {
        if (open.contains(ref)) {
            return MAPPER.createObjectNode();
        }
        var following = new HashSet<>(open);
        following.add(ref);
        String pointer = URLDecoder.decode(ref.substring(1).replace("+", "%2B"), StandardCharsets.UTF_8);
        return resolved(root.at(pointer), root, following) instanceof ObjectNode found ? found : MAPPER.createObjectNode();
    }

    private static List<String> required(JsonNode schema) {
        var required = new ArrayList<String>();
        var declared = schema.path(REQUIRED);
        if (declared.isArray()) {
            declared.forEach(n -> required.add(n.asText()));
        }
        return required;
    }
}
