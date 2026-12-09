package ai.kubemoot.agent.context;

import com.fasterxml.jackson.databind.ObjectMapper;
import dev.langchain4j.agent.tool.ToolSpecification;
import dev.langchain4j.internal.JsonSchemaElementJsonUtils;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

import java.util.LinkedHashMap;
import java.util.List;

/**
 * The characters of tool definitions as they are serialized: each tool's name, description and
 * JSON schema, as one JSON object. A model server wraps a definition in its own envelope, so the
 * figure is the definition's text, the part that grows with the tools an agent has.
 * This is the one measure reported as {@code toolChars}; the scheduler's prompt-size estimate
 * ({@code PromptSize}) is a different, coarser count and is never shown as this figure.
 */
final class ToolDefinitionSize {

    private static final Logger log = LoggerFactory.getLogger(ToolDefinitionSize.class);
    private static final ObjectMapper MAPPER = new ObjectMapper();

    private ToolDefinitionSize() {
    }

    /** Total characters of {@code specs}; zero for none. */
    static long chars(List<ToolSpecification> specs) {
        long total = 0;
        if (specs != null) {
            for (ToolSpecification spec : specs) {
                total += chars(spec);
            }
        }
        return total;
    }

    /** Characters of one definition serialized as JSON. */
    static long chars(ToolSpecification spec) {
        var definition = new LinkedHashMap<String, Object>();
        definition.put("name", spec.name());
        definition.put("description", spec.description());
        if (spec.parameters() != null) {
            definition.put("parameters", JsonSchemaElementJsonUtils.toMap(spec.parameters()));
        }
        try {
            return MAPPER.writeValueAsString(definition).length();
        } catch (com.fasterxml.jackson.core.JsonProcessingException e) {
            log.debug("Could not serialize tool {}: {}", spec.name(), e.getOriginalMessage());
            return (long) nullToEmpty(spec.name()).length() + nullToEmpty(spec.description()).length();
        }
    }

    private static String nullToEmpty(String s) {
        return s == null ? "" : s;
    }
}
