package ai.kubemoot.indexer.source;

import com.fasterxml.jackson.databind.ObjectMapper;
import io.modelcontextprotocol.client.McpClient;
import io.modelcontextprotocol.client.McpSyncClient;
import io.modelcontextprotocol.client.transport.HttpClientSseClientTransport;
import io.modelcontextprotocol.client.transport.HttpClientStreamableHttpTransport;
import io.modelcontextprotocol.spec.McpClientTransport;
import io.modelcontextprotocol.json.McpJsonMapper;
import io.modelcontextprotocol.json.jackson2.JacksonMcpJsonMapper;
import io.modelcontextprotocol.json.schema.jackson2.DefaultJsonSchemaValidator;
import io.modelcontextprotocol.spec.McpSchema;
import java.net.http.HttpClient;
import java.time.Duration;
import java.util.ArrayList;
import java.util.List;
import org.springframework.stereotype.Component;

/**
 * Lists the tools of an MCP server with the protocol's own {@code tools/list}: connects, initializes,
 * lists every page and closes. A tool server is not a registry; it answers the MCP protocol, over
 * streamable HTTP at {@code /mcp} or, behind the stdio bridge, over SSE at {@code /sse}.
 */
@Component
public class McpToolLister {

    /** The transports a server can be reached by. */
    public static final String STREAMABLE_HTTP = "streamable-http";
    public static final String SSE = "sse";

    private static final Duration CONNECT_TIMEOUT = Duration.ofSeconds(10);
    private static final Duration REQUEST_TIMEOUT = Duration.ofSeconds(30);

    private final ObjectMapper mapper = new ObjectMapper();
    private final McpJsonMapper json = new JacksonMcpJsonMapper(mapper);

    /** One tool as the server described it. */
    public record Tool(String name, String description, String inputSchemaJson) {
    }

    /**
     * The tools of the server at {@code baseUrl}, over the given transport.
     *
     * @throws IllegalArgumentException when the transport is unknown
     * @throws IllegalStateException when the server cannot be reached or does not speak MCP
     */
    public List<Tool> list(String baseUrl, String transport) {
        McpSyncClient client = McpClient.sync(transport(baseUrl, transport))
            .requestTimeout(REQUEST_TIMEOUT)
            .jsonSchemaValidator(new DefaultJsonSchemaValidator(mapper))
            .build();
        try {
            client.initialize();
            List<Tool> tools = new ArrayList<>();
            String cursor = null;
            do {
                McpSchema.ListToolsResult page = cursor == null ? client.listTools() : client.listTools(cursor);
                for (McpSchema.Tool tool : page.tools()) {
                    tools.add(new Tool(tool.name(), tool.description() == null ? "" : tool.description(), schemaOf(tool)));
                }
                cursor = page.nextCursor();
            } while (cursor != null && !cursor.isBlank());
            return tools;
        } catch (RuntimeException e) {
            throw new IllegalStateException("Failed to list the tools of the MCP server at " + baseUrl + " over " + transport, e);
        } finally {
            closeQuietly(client);
        }
    }

    private McpClientTransport transport(String baseUrl, String transport) {
        return switch (transport == null ? STREAMABLE_HTTP : transport.toLowerCase()) {
            // HTTP/1.1: the default HTTP/2 client sends an h2c upgrade that several servers refuse.
            case STREAMABLE_HTTP -> HttpClientStreamableHttpTransport.builder(baseUrl)
                .customizeClient(b -> b.version(HttpClient.Version.HTTP_1_1).connectTimeout(CONNECT_TIMEOUT))
                .jsonMapper(json)
                .build();
            case SSE -> HttpClientSseClientTransport.builder(baseUrl)
                .customizeClient(b -> b.version(HttpClient.Version.HTTP_1_1).connectTimeout(CONNECT_TIMEOUT))
                .jsonMapper(json)
                .build();
            default -> throw new IllegalArgumentException(
                "Unknown MCP transport '" + transport + "': use " + STREAMABLE_HTTP + " or " + SSE);
        };
    }

    private String schemaOf(McpSchema.Tool tool) {
        if (tool.inputSchema() == null) {
            return null;
        }
        try {
            return mapper.writeValueAsString(tool.inputSchema());
        } catch (com.fasterxml.jackson.core.JsonProcessingException e) {
            return null;
        }
    }

    private static void closeQuietly(McpSyncClient client) {
        try {
            client.close();
        } catch (RuntimeException ignored) {
            // The connection is gone either way.
        }
    }
}
