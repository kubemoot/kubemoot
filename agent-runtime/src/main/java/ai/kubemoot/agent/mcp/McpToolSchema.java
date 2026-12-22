package ai.kubemoot.agent.mcp;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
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
 * References and shapes a model server may refuse are handled by {@link ToolSchemaReferences}.
 */
final class McpToolSchema {

    private static final Logger log = LoggerFactory.getLogger(McpToolSchema.class);
    private static final ObjectMapper MAPPER = new ObjectMapper();
    private static final String PROPERTIES = "properties";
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
                element(toolName, e.getKey(), e.getValue(), schema)));
        return elements;
    }

    private JsonSchemaElement element(String toolName, String name, JsonNode schema, JsonNode root) {
        if (schema.isObject()) {
            return JsonRawSchema.from(new ToolSchemaReferences(root).resolve(schema).toString());
        }
        if (warned.add(toolName + '\u0000' + name)) {
            log.warn("Tool {} parameter {} has a schema that is not a JSON object; the model is told it takes any value",
                    toolName, name);
        }
        return JsonRawSchema.from(ANY_VALUE);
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
