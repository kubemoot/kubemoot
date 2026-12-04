package ai.kubemoot.indexer.source;

import java.util.HashMap;
import java.util.Map;
import org.springframework.ai.document.Document;

/**
 * The document of one MCP tool, the same shape for every source that describes tools (a registry's
 * catalog, a server's tools/list): searchable text of the server, the tool and their descriptions,
 * and the metadata the tool search reads.
 */
final class ToolDocuments {

    static final String META_SOURCE = "source";
    static final String META_SERVER_NAME = "server_name";
    static final String META_TOOL_NAME = "tool_name";
    static final String META_FULL_TOOL_NAME = "full_tool_name";
    static final String META_PARAMETERS = "parameters";

    private ToolDocuments() {
    }

    /**
     * A tool's document. {@code source} says where the description came from and is the value of the
     * {@code source} metadata; the caller adds whatever else its source knows.
     */
    static Document tool(String source, String serverName, String serverDescription, String toolName,
                         String toolDescription, String inputSchemaJson, Map<String, Object> extra) {
        String content = String.format("""
            Server: %s
            Tool: %s
            Description: %s
            Server Description: %s
            """,
            serverName, toolName, toolDescription, serverDescription);

        Map<String, Object> metadata = new HashMap<>(extra);
        metadata.put(META_SOURCE, source);
        metadata.put(META_SERVER_NAME, serverName);
        metadata.put(META_TOOL_NAME, toolName);
        metadata.put(META_FULL_TOOL_NAME, serverName + ":" + toolName);
        if (inputSchemaJson != null) {
            metadata.put(META_PARAMETERS, inputSchemaJson);
        }
        return new Document(content, metadata);
    }
}
