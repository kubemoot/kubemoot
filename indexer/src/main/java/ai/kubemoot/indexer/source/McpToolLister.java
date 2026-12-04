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
import java.time.Instant;
import java.util.ArrayList;
import java.util.Comparator;
import java.util.HashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.concurrent.ConcurrentHashMap;
import org.springframework.stereotype.Component;

/**
 * Lists the tools of an MCP server with the protocol's own {@code tools/list}: connects, initializes,
 * lists every page (within limits) and closes. A tool server is not a registry; it answers the MCP protocol, over
 * streamable HTTP at {@code /mcp} or, behind the stdio bridge, over SSE at {@code /sse}.
 */
@Component
public class McpToolLister {

    /** The transports a server can be reached by. */
    public static final String STREAMABLE_HTTP = "streamable-http";
    public static final String SSE = "sse";

    private static final Duration CONNECT_TIMEOUT = Duration.ofSeconds(10);
    private static final Duration REQUEST_TIMEOUT = Duration.ofSeconds(30);

    /** The most pages a server may take to list its tools; no real server has more. */
    static final int MAX_PAGES = 50;
    /** The most tools one server may list. A tool index of more is a server that is not describing tools. */
    static final int MAX_TOOLS = 2000;
    /** The longest the whole listing may take, whatever each request does. */
    static final Duration MAX_LISTING_TIME = Duration.ofMinutes(2);

    private final ObjectMapper mapper = new ObjectMapper();
    private final McpJsonMapper json = new JacksonMcpJsonMapper(mapper);
    private final int maxPages;
    private final int maxTools;
    private final Duration maxListingTime;
    /** One listing per server for the run: the checksum and the index read the same one. */
    private final Map<String, List<Tool>> listings = new ConcurrentHashMap<>();

    public McpToolLister() {
        this(MAX_PAGES, MAX_TOOLS, MAX_LISTING_TIME);
    }

    McpToolLister(int maxPages, int maxTools, Duration maxListingTime) {
        this.maxPages = maxPages;
        this.maxTools = maxTools;
        this.maxListingTime = maxListingTime;
    }

    /** One tool as the server described it, with credentials for nothing. */
    public record Tool(String name, String description, String inputSchemaJson) {
    }

    /** How a server is asked to authenticate the listing: a bearer token, or an API key in a header. */
    public record Auth(String bearerToken, String apiKey, String apiKeyHeader) {
        public static final Auth NONE = new Auth(null, null, null);

        private boolean present() {
            return (bearerToken != null && !bearerToken.isBlank()) || (apiKey != null && !apiKey.isBlank());
        }
    }

    /**
     * The tools of the server at {@code baseUrl}, over the given transport, sorted by name. The first
     * listing for a server in a run is the one every caller gets, so the checksum and the index agree.
     *
     * @throws IllegalArgumentException when the transport is unknown
     * @throws IllegalStateException when the server cannot be reached, does not speak MCP, or does not
     *     finish describing its tools within the limits; nothing partial is ever returned
     */
    /** The credential the indexer was given for the server it lists. */
    public static Auth authOf(ai.kubemoot.indexer.config.IndexerConfig config) {
        return new Auth(config.mcpServerBearerToken(), config.mcpServerApiKey(), config.mcpServerAuthHeader());
    }

    public List<Tool> list(String baseUrl, String transport) {
        return list(baseUrl, transport, Auth.NONE);
    }

    public List<Tool> list(String baseUrl, String transport, Auth auth) {
        String key = baseUrl + "|" + transport;
        List<Tool> known = listings.get(key);
        if (known != null) {
            return known;
        }
        List<Tool> listed = fetch(baseUrl, transport, auth == null ? Auth.NONE : auth);
        listings.put(key, listed);
        return listed;
    }

    private List<Tool> fetch(String baseUrl, String transport, Auth auth) {
        McpSyncClient client = McpClient.sync(transport(baseUrl, transport, auth))
            .requestTimeout(REQUEST_TIMEOUT)
            .jsonSchemaValidator(new DefaultJsonSchemaValidator(mapper))
            .build();
        try {
            client.initialize();
            List<Tool> tools = collect(client, baseUrl);
            tools.sort(Comparator.comparing(Tool::name));
            return List.copyOf(tools);
        } catch (ListingLimitException e) {
            throw new IllegalStateException(e.getMessage(), e);
        } catch (RuntimeException e) {
            throw new IllegalStateException("Failed to list the tools of the MCP server at " + redact(baseUrl) + " over " + transport, e);
        } finally {
            closeQuietly(client);
        }
    }

    /** Every page, until the server says there is no more, or a limit says it will never finish. */
    private List<Tool> collect(McpSyncClient client, String baseUrl) {
        Instant deadline = Instant.now().plus(maxListingTime);
        Set<String> cursors = new HashSet<>();
        List<Tool> tools = new ArrayList<>();
        String cursor = null;
        int pages = 0;
        do {
            checkTime(++pages, deadline, baseUrl);
            // One page at a time: listTools() with no cursor follows every cursor itself, which is the loop this bounds.
            McpSchema.ListToolsResult page = client.listTools(cursor);
            for (McpSchema.Tool tool : page.tools()) {
                tools.add(new Tool(tool.name(), tool.description() == null ? "" : tool.description(), schemaOf(tool)));
            }
            checkSize(tools.size(), baseUrl);
            cursor = nextCursor(page, cursors, baseUrl);
        } while (cursor != null);
        return tools;
    }

    /** The next page's cursor, or null at the end; a cursor seen before is a listing that loops. */
    private String nextCursor(McpSchema.ListToolsResult page, Set<String> seen, String baseUrl) {
        String cursor = page.nextCursor();
        if (cursor == null || cursor.isBlank()) {
            return null;
        }
        if (!seen.add(cursor)) {
            throw new ListingLimitException("The MCP server at " + redact(baseUrl) + " returned the page cursor '" + cursor
                + "' twice: its listing loops, so nothing is indexed");
        }
        return cursor;
    }

    private void checkTime(int page, Instant deadline, String baseUrl) {
        if (page > maxPages) {
            throw new ListingLimitException("The MCP server at " + redact(baseUrl) + " listed more than " + maxPages
                + " pages of tools and has not finished: it never ends its listing, so nothing is indexed");
        }
        if (Instant.now().isAfter(deadline)) {
            throw new ListingLimitException("The MCP server at " + redact(baseUrl) + " took longer than " + maxListingTime.toSeconds()
                + " seconds to list its tools, so nothing is indexed");
        }
    }

    private void checkSize(int tools, String baseUrl) {
        if (tools > maxTools) {
            throw new ListingLimitException("The MCP server at " + redact(baseUrl) + " listed more than " + maxTools
                + " tools: that is not a tool server's description of itself, so nothing is indexed");
        }
    }

    /** A listing that does not finish within the limits. */
    private static final class ListingLimitException extends RuntimeException {
        ListingLimitException(String message) {
            super(message);
        }
    }

    /** The address without credentials: userinfo in a URL is a secret. */
    static String redact(String url) {
        return url == null ? null : url.replaceAll("(?i)(\\w[\\w+.-]*://)[^/@\\s]+@", "$1***@");
    }

    private McpClientTransport transport(String baseUrl, String transport, Auth auth) {
        return switch (transport == null ? STREAMABLE_HTTP : transport.toLowerCase()) {
            // HTTP/1.1: the default HTTP/2 client sends an h2c upgrade that several servers refuse.
            case STREAMABLE_HTTP -> HttpClientStreamableHttpTransport.builder(baseUrl)
                .customizeClient(b -> b.version(HttpClient.Version.HTTP_1_1).connectTimeout(CONNECT_TIMEOUT))
                .requestBuilder(requestBuilder(auth))
                .jsonMapper(json)
                .build();
            case SSE -> HttpClientSseClientTransport.builder(baseUrl)
                .customizeClient(b -> b.version(HttpClient.Version.HTTP_1_1).connectTimeout(CONNECT_TIMEOUT))
                .requestBuilder(requestBuilder(auth))
                .jsonMapper(json)
                .build();
            default -> throw new IllegalArgumentException(
                "Unknown MCP transport '" + transport + "': use " + STREAMABLE_HTTP + " or " + SSE);
        };
    }

    /** The request every call starts from, with the credential the server asks for: a bearer token wins over an API key, as it does for the gateway. */
    private static java.net.http.HttpRequest.Builder requestBuilder(Auth auth) {
        java.net.http.HttpRequest.Builder request = java.net.http.HttpRequest.newBuilder();
        if (!auth.present()) {
            return request;
        }
        if (auth.bearerToken() != null && !auth.bearerToken().isBlank()) {
            request.header("Authorization", "Bearer " + auth.bearerToken().strip());
        } else {
            String header = auth.apiKeyHeader() == null || auth.apiKeyHeader().isBlank() ? "X-API-Key" : auth.apiKeyHeader();
            request.header(header, auth.apiKey().strip());
        }
        return request;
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
