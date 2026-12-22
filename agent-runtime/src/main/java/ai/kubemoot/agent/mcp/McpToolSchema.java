package ai.kubemoot.agent.mcp;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import com.fasterxml.jackson.databind.node.ObjectNode;
import com.fasterxml.jackson.databind.node.TextNode;
import dev.langchain4j.model.chat.request.json.JsonObjectSchema;
import dev.langchain4j.model.chat.request.json.JsonRawSchema;
import dev.langchain4j.model.chat.request.json.JsonSchemaElement;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.concurrent.ConcurrentHashMap;

/**
 * Turns an MCP tool's input schema into the parameters the model is told about. Each parameter's
 * schema is passed through as the tool server declared it, so the model knows the type it must send.
 * <p>
 * LangChain4j writes definitions under {@code $defs} only, so {@code definitions} are sent there and
 * the references to them are rewritten to match.
 */
final class McpToolSchema {

    private static final Logger log = LoggerFactory.getLogger(McpToolSchema.class);
    private static final ObjectMapper MAPPER = new ObjectMapper();
    private static final String REF = "$ref";
    private static final String DEFS = "$defs";
    private static final String DEFINITIONS = "definitions";
    private static final String OLD_REF_PREFIX = "#/definitions/";
    private static final String REF_PREFIX = "#/$defs/";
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
        if (!schema.has("properties")) {
            return null;
        }
        // A copy: the references are rewritten in place, and the input belongs to the caller.
        schema = schema.deepCopy();
        if (schema.has(DEFINITIONS)) {
            pointRefsAtDefs(schema);
        }
        var builder = JsonObjectSchema.builder()
                .addProperties(elements(toolName, schema.path("properties")));
        var required = required(schema);
        if (!required.isEmpty()) {
            builder.required(required);
        }
        var definitions = new LinkedHashMap<String, JsonSchemaElement>();
        definitions.putAll(elements(toolName, schema.path(DEFINITIONS)));
        definitions.putAll(elements(toolName, schema.path(DEFS)));
        if (!definitions.isEmpty()) {
            builder.definitions(definitions);
        }
        return builder.build();
    }

    private Map<String, JsonSchemaElement> elements(String toolName, JsonNode schemas) {
        var elements = new LinkedHashMap<String, JsonSchemaElement>();
        schemas.properties().forEach(e -> elements.put(e.getKey(), element(toolName, e.getKey(), e.getValue())));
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

    private static void pointRefsAtDefs(JsonNode node) {
        if (node instanceof ObjectNode object && object.path(REF).asText().startsWith(OLD_REF_PREFIX)) {
            object.set(REF, TextNode.valueOf(REF_PREFIX + object.path(REF).asText().substring(OLD_REF_PREFIX.length())));
        }
        node.forEach(McpToolSchema::pointRefsAtDefs);
    }

    private static List<String> required(JsonNode schema) {
        var required = new ArrayList<String>();
        var declared = schema.path("required");
        if (declared.isArray()) {
            declared.forEach(n -> required.add(n.asText()));
        }
        return required;
    }
}
