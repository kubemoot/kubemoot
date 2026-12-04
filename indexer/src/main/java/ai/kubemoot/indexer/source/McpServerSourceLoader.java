package ai.kubemoot.indexer.source;

import ai.kubemoot.indexer.config.IndexerConfig;
import java.util.List;
import java.util.Map;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.ai.document.Document;
import org.springframework.stereotype.Component;

/**
 * Loads the tools of one MCP server as documents, by asking the server for them with {@code tools/list}.
 * This is the source of a tool index: the server is the source of truth for its own tools, and it is
 * not a registry, so nothing here calls a registry API.
 */
@Component
public class McpServerSourceLoader implements SourceLoader {

    /** The source type and the value of the {@code source} metadata of its documents. */
    public static final String SOURCE_TYPE = "mcp-server";

    private static final Logger logger = LoggerFactory.getLogger(McpServerSourceLoader.class);
    private static final String META_SERVER_URL = "server_url";

    private final IndexerConfig config;
    private final McpToolLister lister;

    public McpServerSourceLoader(IndexerConfig config, McpToolLister lister) {
        this.config = config;
        this.lister = lister;
    }

    @Override
    public boolean supports(String sourceType) {
        return SOURCE_TYPE.equalsIgnoreCase(sourceType);
    }

    @Override
    public List<Document> load() {
        String url = config.mcpServerUrl();
        if (url == null || url.isBlank()) {
            throw new IllegalArgumentException("KUBEMOOT_MCP_SERVER_URL is required for mcp-server source");
        }
        String serverName = serverName(url);
        logger.info("Listing the tools of MCP server {} at {} over {}", serverName, url, config.mcpServerTransport());

        List<McpToolLister.Tool> tools = lister.list(url, config.mcpServerTransport(), McpToolLister.authOf(config));
        List<Document> documents = tools.stream()
            .map(tool -> ToolDocuments.tool(SOURCE_TYPE, serverName, "", tool.name(), tool.description(),
                tool.inputSchemaJson(), Map.of(META_SERVER_URL, url)))
            .toList();
        logger.info("Loaded {} tool documents from MCP server {}", documents.size(), serverName);
        return documents;
    }

    /** What the server's tools are filed under: its name, else the host of its address. */
    private String serverName(String url) {
        if (config.mcpServerName() != null && !config.mcpServerName().isBlank()) {
            return config.mcpServerName();
        }
        return java.net.URI.create(url).getHost();
    }
}
