package ai.kubemoot.agent.gateway;

import ai.kubemoot.agent.gateway.GatewayClient.ToolCallResult;
import ai.kubemoot.agent.gateway.GatewayClient.ToolInfo;
import ai.kubemoot.agent.logging.LogContent;
import com.fasterxml.jackson.databind.ObjectMapper;
import io.modelcontextprotocol.client.McpClient;
import io.modelcontextprotocol.client.McpSyncClient;
import io.modelcontextprotocol.client.transport.HttpClientStreamableHttpTransport;
import io.modelcontextprotocol.json.McpJsonMapper;
import io.modelcontextprotocol.json.jackson2.JacksonMcpJsonMapper;
import io.modelcontextprotocol.json.schema.jackson2.DefaultJsonSchemaValidator;
import io.modelcontextprotocol.spec.McpError;
import io.modelcontextprotocol.spec.McpSchema;
import java.io.IOException;
import java.net.URI;
import java.net.http.HttpClient;
import java.time.Duration;
import java.util.ArrayList;
import java.util.List;
import java.util.Map;
import java.util.concurrent.ConcurrentHashMap;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

/**
 * The agent's tools through the tool gateway's proxy: MCP over streamable HTTP at {@code /mcp}, with the
 * agent's projected ServiceAccount token on every request. The proxy lists only the tools the agent's
 * account may use and refuses any other, so what the agent is offered and what it may call are one
 * answer, given by the proxy. The token is read from its file for each request, because the kubelet
 * renews it in place. A refused call comes back as a tool error the agent can report, never as an
 * exception.
 */
public final class ProxyTools {

    private static final Logger log = LoggerFactory.getLogger(ProxyTools.class);
    private static final Duration CONNECT_TIMEOUT = Duration.ofSeconds(10);
    private static final Duration REQUEST_TIMEOUT = Duration.ofSeconds(30);
    private static final String SERVER_KEY = "kubemoot.ai/server";
    private static final String TOOL_KEY = "kubemoot.ai/tool";
    private static final String PER_PERSON_KEY = "kubemoot.ai/perPerson";
    /** Joins a server and a tool in the name the gateway lists when two servers offer one name. */
    private static final String SEPARATOR = "__";
    /** JSON binding for the MCP SDK: Jackson 2, with no ServiceLoader lookup, which the native image does not register. */
    private static final McpJsonMapper MCP_JSON = new JacksonMcpJsonMapper(new ObjectMapper());

    /** Reads the agent's current token. */
    @FunctionalInterface
    public interface TokenSource {
        String read() throws IOException;
    }

    private final URI endpoint;
    private final TokenSource token;
    private final ObjectMapper mapper;
    private volatile McpSyncClient client;
    /** The name the gateway lists each tool by, from the last list: a call is made under that name. */
    private final Map<String, String> listedNames = new ConcurrentHashMap<>();

    public ProxyTools(String endpoint, TokenSource token, ObjectMapper mapper) {
        this.endpoint = URI.create(endpoint);
        this.token = token;
        this.mapper = mapper;
    }

    /** The tools the proxy lists for this agent, each with its server and its name at that server. */
    public List<ToolInfo> list() {
        var out = new ArrayList<ToolInfo>();
        try {
            String cursor = null;
            do {
                var page = cursor == null ? connected().listTools() : connected().listTools(cursor);
                for (var tool : page.tools()) {
                    out.add(toolInfo(tool));
                }
                cursor = page.nextCursor();
            } while (cursor != null);
        } catch (RuntimeException e) {
            drop();
            throw e;
        }
        return out;
    }

    private ToolInfo toolInfo(McpSchema.Tool tool) {
        Map<String, Object> meta = tool.meta() == null ? Map.of() : tool.meta();
        String server = meta.get(SERVER_KEY) instanceof String s ? s : "";
        String name = meta.get(TOOL_KEY) instanceof String t ? t : tool.name();
        if (server.isEmpty() && tool.name().contains(SEPARATOR)) {
            // A gateway that does not say which server offers a tool still names it server__tool where two share one.
            int at = tool.name().indexOf(SEPARATOR);
            server = tool.name().substring(0, at);
            name = tool.name().substring(at + SEPARATOR.length());
        }
        listedNames.put(key(server, name), tool.name());
        boolean perPerson = Boolean.TRUE.equals(meta.get(PER_PERSON_KEY));
        return new ToolInfo(name, tool.description() == null ? "" : tool.description(), tool.inputSchema(), server, perPerson);
    }

    private static String key(String server, String name) {
        return server + '\u0000' + name;
    }

    /** Calls the tool under the name the proxy lists it by. A refusal or a failure is the result's error. */
    public ToolCallResult call(String server, String toolName, Map<String, Object> arguments, Map<String, Object> meta) {
        String listed = listedNames.getOrDefault(key(server == null ? "" : server, toolName), toolName);
        var request = McpSchema.CallToolRequest.builder(listed).arguments(arguments == null ? Map.of() : arguments);
        if (meta != null && !meta.isEmpty()) {
            request.meta(meta);
        }
        try {
            var result = connected().callTool(request.build());
            return toResult(toolName, result);
        } catch (McpError refused) {
            // The proxy answers a tool the account may not use like a tool that does not exist.
            log.warn("The tool gateway refused tool {}: {}", toolName, LogContent.reason(refused));
            return new ToolCallResult(toolName, false, null,
                    "The tool gateway refused " + toolName + " for this agent: " + refused.getMessage());
        } catch (RuntimeException e) {
            drop();
            log.warn("The tool gateway could not be reached for tool {}: {}", toolName, LogContent.reason(e));
            return new ToolCallResult(toolName, false, null,
                    "The tool gateway did not accept the call to " + toolName + ": " + describe(e));
        }
    }

    private static String describe(RuntimeException e) {
        String message = e.getMessage();
        return message == null || message.isBlank() ? e.getClass().getSimpleName() : message;
    }

    private static ToolCallResult toResult(String toolName, McpSchema.CallToolResult result) {
        String content = null;
        if (result.content() != null && !result.content().isEmpty()
                && result.content().getFirst() instanceof McpSchema.TextContent text) {
            content = text.text();
        }
        boolean failed = Boolean.TRUE.equals(result.isError());
        return new ToolCallResult(toolName, !failed, content, failed ? content : null);
    }

    private McpSyncClient connected() {
        var current = client;
        if (current != null) {
            return current;
        }
        synchronized (this) {
            if (client == null) {
                client = connect();
            }
            return client;
        }
    }

    private McpSyncClient connect() {
        var transport = HttpClientStreamableHttpTransport
                .builder(endpoint.getScheme() + "://" + endpoint.getAuthority())
                .endpoint(endpoint.getPath().isEmpty() ? "/mcp" : endpoint.getPath())
                // HTTP/1.1: the proxy is not asked to upgrade a plain connection.
                .customizeClient(builder -> builder.version(HttpClient.Version.HTTP_1_1).connectTimeout(CONNECT_TIMEOUT))
                .httpRequestCustomizer((request, method, uri, body, context) -> request.header("Authorization", bearer()))
                .jsonMapper(MCP_JSON)
                .build();
        var created = McpClient.sync(transport)
                .requestTimeout(REQUEST_TIMEOUT)
                .jsonSchemaValidator(new DefaultJsonSchemaValidator(mapper))
                .build();
        try {
            created.initialize();
        } catch (RuntimeException e) {
            closeQuietly(created);
            throw e;
        }
        return created;
    }

    /** The header of one request, from the token file as it is now. An unreadable token sends no request. */
    private String bearer() {
        try {
            String value = token.read().strip();
            if (value.isEmpty()) {
                throw new IllegalStateException("the tool gateway token file is empty");
            }
            return "Bearer " + value;
        } catch (IOException e) {
            throw new IllegalStateException("the tool gateway token cannot be read: " + e.getClass().getSimpleName(), e);
        }
    }

    private synchronized void drop() {
        var stale = client;
        client = null;
        if (stale != null) {
            closeQuietly(stale);
        }
    }

    private static void closeQuietly(McpSyncClient c) {
        try {
            c.close();
        } catch (RuntimeException e) {
            log.debug("Closing the tool gateway client failed: {}", LogContent.reason(e));
        }
    }
}
