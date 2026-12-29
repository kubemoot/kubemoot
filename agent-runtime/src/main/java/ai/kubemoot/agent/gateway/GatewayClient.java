package ai.kubemoot.agent.gateway;

import ai.kubemoot.agent.logging.LogContent;
import ai.kubemoot.agent.config.AgentProperties;
import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

import jakarta.annotation.PostConstruct;
import jakarta.enterprise.context.ApplicationScoped;
import java.net.URI;
import java.net.http.HttpClient;
import java.net.http.HttpRequest;
import java.net.http.HttpResponse;
import java.time.Duration;
import java.util.List;
import java.util.Map;
import java.util.Optional;
import java.util.LinkedHashMap;

/**
 * Client for interacting with the MCP Gateway.
 *
 * The gateway provides a unified endpoint for accessing multiple MCP servers.
 * Tools are accessed via the gateway's routing mechanism rather than direct
 * connections to individual MCP servers.
 */
@ApplicationScoped
public class GatewayClient {

    private static final Logger log = LoggerFactory.getLogger(GatewayClient.class);
    private static final Duration DEFAULT_TIMEOUT = Duration.ofSeconds(30);

    private final AgentProperties.Gateway gatewayConfig;
    private final HttpClient httpClient;
    private final ObjectMapper mapper;
    private final String endpoint;
    /** Set when the endpoint is the tool gateway's proxy: tools go through it over MCP. */
    private final ToolProxy proxy;
    private final java.util.Optional<java.nio.file.Path> tokenFile;
    /** Set when the agent has a token for calls between crews. */
    private final java.util.Optional<java.nio.file.Path> crewTokenFile;
    /** The header on which the agent presents it; the gateway sends it on only to a server registered for it. */
    public static final String CREW_TOKEN_HEADER = "X-Kubemoot-Crew-Token";
    /** Why the last tool-list read failed; null when it succeeded. */
    private volatile String lastListError;

    public GatewayClient(AgentProperties properties, ObjectMapper mapper, ToolProxy.Factory proxies) {
        this.gatewayConfig = properties.gateway();
        this.mapper = mapper;
        this.endpoint = getEndpointFromConfig();
        this.httpClient = HttpClient.newBuilder()
                .connectTimeout(Duration.ofSeconds(10))
                .build();
        this.tokenFile = gatewayConfig.tokenFile().filter(f -> !f.isBlank()).map(java.nio.file.Path::of);
        this.crewTokenFile = gatewayConfig.peerTokenFile().filter(f -> !f.isBlank()).map(java.nio.file.Path::of);
        this.proxy = createProxy(proxies);
    }

    private ToolProxy createProxy(ToolProxy.Factory proxies) {
        if (!gatewayConfig.viaProxy() || tokenFile.isEmpty() || endpoint.isEmpty()) {
            return null;
        }
        var crewToken = crewTokenFile.isPresent() ? (ToolProxy.TokenSource) this::readCrewToken : null;
        return proxies.create(endpoint, this::readToken, crewToken, mapper);
    }

    /** The agent's token as the file holds it now; the kubelet renews the file in place, so it is read for each request. */
    private String readToken() throws java.io.IOException {
        return java.nio.file.Files.readString(tokenFile.orElseThrow());
    }

    /** The crew's token for calls between crews, as its file holds it now. */
    private String readCrewToken() throws java.io.IOException {
        return java.nio.file.Files.readString(crewTokenFile.orElseThrow());
    }

    /** True when tools go through the tool gateway's proxy, with the agent's token. */
    public boolean viaProxy() {
        return proxy != null;
    }

    private String getEndpointFromConfig() {
        return gatewayConfig.endpoint().orElse("");
    }

    @PostConstruct
    public void initialize() {
        if (endpoint != null && !endpoint.isEmpty()) {
            log.info("Gateway client initialized for endpoint: {}", endpoint);
        }
    }

    public boolean isConfigured() {
        return endpoint != null && !endpoint.isEmpty();
    }

    /** The gateway's address, empty when none is configured. */
    public String endpoint() {
        return endpoint == null ? "" : endpoint;
    }

    /**
     * Why the most recent {@link #listTools()} could not read the gateway (it answers an
     * error with an empty list), or empty when that read worked.
     */
    public Optional<String> lastListError() {
        return Optional.ofNullable(lastListError);
    }

    /**
     * List all tools available through the gateway.
     *
     * Body shape: {"count": N, "tools": [{"name": ..., "description": ..., "inputSchema": ...}, ...]}
     * Parsed via readTree to avoid the GraalVM-native Jackson record reflection
     * trap (NPE with null message when ObjectMapper has no reflection metadata
     * for a record type).
     */
    public List<ToolInfo> listTools() {
        if (proxy != null) {
            return listThroughProxy();
        }
        try {
            var request = authorized(HttpRequest.newBuilder()
                    .uri(URI.create(endpoint + "/admin/tools"))
                    .timeout(DEFAULT_TIMEOUT)
                    .GET())
                    .build();

            var response = httpClient.send(request, HttpResponse.BodyHandlers.ofString());
            if (response.statusCode() < 200 || response.statusCode() >= 300) {
                return listFailed("gateway answered HTTP " + response.statusCode() + refusalIn(response), null);
            }
            var out = parseTools(mapper.readTree(response.body()));
            lastListError = null;
            return out;
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
            return listFailed("gateway unreachable: interrupted", e);
        } catch (Exception e) {
            return listFailed("gateway unreachable: " + e.getClass().getSimpleName()
                    + (e.getMessage() == null ? "" : " " + e.getMessage()), e);
        }
    }

    private List<ToolInfo> listThroughProxy() {
        try {
            var out = proxy.list();
            lastListError = null;
            return out;
        } catch (RuntimeException e) {
            return listFailed("tool gateway unreachable or refused the agent: " + e.getClass().getSimpleName()
                    + (e.getMessage() == null ? "" : " " + e.getMessage()), e);
        }
    }

    /** Adds the agent's token, as its file holds it now, to a request to the gateway. */
    private HttpRequest.Builder authorized(HttpRequest.Builder request) throws java.io.IOException {
        return tokenFile.isEmpty() ? request : request.header("Authorization", "Bearer " + readToken().strip());
    }

    /** The sentence a gateway that refuses the caller (401, 403) gives in its body's {@code error}, or empty. */
    private String refusalIn(HttpResponse<String> response) {
        if (response.statusCode() != 401 && response.statusCode() != 403) {
            return "";
        }
        try {
            String error = mapper.readTree(response.body()).path("error").asText("");
            return error.isEmpty() ? "" : ": " + error;
        } catch (java.io.IOException e) {
            return "";
        }
    }

    /**
     * The tools one person may use, as the gateway lists them for that person: the same shape as
     * {@link #listTools()}, with a server that carries the person's own credential offering only
     * what its service gives that person's token. The gateway does not take the two ids on trust: it
     * asks its credential broker, which answers only for the conversation's real owner.
     *
     * @return the list, or empty when the gateway could not answer; a caller never treats an
     *         unanswered question as a reason to offer the shared list's per-person tools
     */
    public Optional<List<ToolInfo>> listToolsFor(String conversationId, String principalId) {
        try {
            var body = mapper.writeValueAsString(Map.of("conversationId", conversationId, "principalId", principalId));
            var request = authorized(HttpRequest.newBuilder()
                    .uri(URI.create(endpoint + "/tools/for-caller"))
                    .timeout(DEFAULT_TIMEOUT)
                    .header("Content-Type", "application/json")
                    .POST(HttpRequest.BodyPublishers.ofString(body)))
                    .build();
            var response = httpClient.send(request, HttpResponse.BodyHandlers.ofString());
            if (response.statusCode() < 200 || response.statusCode() >= 300) {
                log.warn("The gateway could not list one person's tools: HTTP {}", response.statusCode());
                return Optional.empty();
            }
            return Optional.of(parseTools(mapper.readTree(response.body())));
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
            return Optional.empty();
        } catch (Exception e) {
            log.warn("The gateway could not list one person's tools: {}", e.getClass().getSimpleName());
            return Optional.empty();
        }
    }

    /** Remember why the read failed and answer with the empty list callers already expect. */
    private List<ToolInfo> listFailed(String reason, Exception cause) {
        lastListError = reason;
        log.error("Failed to list gateway tools: {}", reason, cause);
        return List.of();
    }

    private static List<ToolInfo> parseTools(JsonNode root) {
        var toolsNode = root.path("tools");
        if (toolsNode.isMissingNode() || !toolsNode.isArray()) {
            return List.of();
        }
        var out = new java.util.ArrayList<ToolInfo>(toolsNode.size());
        for (var t : toolsNode) {
            out.add(new ToolInfo(
                    t.path("name").asText(""),
                    t.path("description").asText(""),
                    t.path("inputSchema").isMissingNode() ? null : t.get("inputSchema"),
                    t.path("serverName").asText(""),
                    t.path("perPerson").asBoolean(false),
                    t.path("workspace").asBoolean(false)));
        }
        return out;
    }

    /**
     * Call a tool through the gateway.
     *
     * Request body shape: {"arguments": {...}}
     * Response body shape: {"isError": bool, "content": "..."}
     *
     * Both sides use manual Jackson serialization/deserialization
     * (writeValueAsString on a Map, readTree on the response) to avoid
     * the GraalVM-native record reflection trap. The previous version
     * used `mapper.writeValueAsString(new ToolCallRequest(...))` +
     * `mapper.readValue(body, ToolCallResponse.class)` on Java records,
     * which fails silently with a null-message NPE in native builds.
     */
    public ToolCallResult callTool(String toolName, Map<String, Object> arguments) {
        return callTool(toolName, arguments, Map.of());
    }

    /**
     * Calls the tool with the MCP per-request metadata ({@code _meta}) the gateway forwards
     * to the tool's server; an empty map sends none.
     */
    public ToolCallResult callTool(String toolName, Map<String, Object> arguments, Map<String, Object> meta) {
        return callTool("", toolName, arguments, meta);
    }

    /**
     * Calls the tool on the named server only: the gateway routes the call to that server and to no
     * other. An empty server sends the bare name, which the gateway routes only when exactly one
     * server offers it.
     */
    public ToolCallResult callTool(String server, String toolName, Map<String, Object> arguments,
                                   Map<String, Object> meta) {
        log.debug("Calling tool {} via gateway ({} arguments)", toolName, arguments == null ? 0 : arguments.size());
        LogContent.debug(log, "Tool {} arguments: {}", toolName, arguments);

        if (proxy != null) {
            return proxy.call(server, toolName, arguments, meta);
        }
        try {
            var body = mapper.writeValueAsString(callBody(server, arguments, meta));
            var request = authorized(HttpRequest.newBuilder()
                    .uri(URI.create(endpoint + "/tools/" + toolName + "/call"))
                    .timeout(DEFAULT_TIMEOUT)
                    .header("Content-Type", "application/json")
                    .POST(HttpRequest.BodyPublishers.ofString(body)));
            if (crewTokenFile.isPresent()) {
                request.header(CREW_TOKEN_HEADER, readCrewToken().strip());
            }

            var response = httpClient.send(request.build(), HttpResponse.BodyHandlers.ofString());
            if (response.statusCode() < 200 || response.statusCode() >= 300) {
                var msg = "Gateway returned HTTP " + response.statusCode() + ": " + response.body();
                log.error("Tool call {} failed: gateway returned HTTP {} ({})", toolName, response.statusCode(),
                        LogContent.size(response.body()));
                LogContent.debug(log, "Tool call {} failure body: {}", toolName, response.body());
                return new ToolCallResult(toolName, false, null, msg);
            }
            var root = mapper.readTree(response.body());
            boolean isError = root.path("isError").asBoolean(false);
            String content = root.path("content").asText("");

            return new ToolCallResult(
                    toolName,
                    !isError,
                    content,
                    isError ? content : null
            );
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
            log.error("Tool call {} was interrupted", toolName);
            return new ToolCallResult(toolName, false, null, "Gateway error: " + e.getClass().getSimpleName());
        } catch (Exception e) {
            log.error("Tool call {} failed: {}: {}", toolName, e.getClass().getSimpleName(), LogContent.reason(e));
            LogContent.debug(log, "Tool call {} failure detail", toolName, e);
            String detail = e.getMessage() != null ? e.getMessage() : e.getClass().getSimpleName();
            return new ToolCallResult(toolName, false, null, "Gateway error: " + detail);
        }
    }

    /** The JSON body of a tool call: the arguments, and {@code _meta} when there is any. */
    static Map<String, Object> callBody(Map<String, Object> arguments, Map<String, Object> meta) {
        return callBody("", arguments, meta);
    }

    /** The JSON body of a call to a named server: {@code server}, the arguments, and {@code _meta} when any. */
    static Map<String, Object> callBody(String server, Map<String, Object> arguments, Map<String, Object> meta) {
        var body = new LinkedHashMap<String, Object>();
        if (server != null && !server.isEmpty()) {
            body.put("server", server);
        }
        body.put("arguments", arguments);
        if (meta != null && !meta.isEmpty()) {
            body.put("_meta", meta);
        }
        return body;
    }

    public String getEndpoint() {
        return endpoint;
    }

    // Public DTOs — caller-side records, never deserialized by Jackson, so
    // safe in native mode. The wire-format DTOs that used to live here
    // (ToolListResponse, ToolInfoDto, ToolCallRequest, ToolCallResponse)
    // were Jackson-deserialized records that hit the GraalVM reflection
    // trap; readTree + manual extraction replaces them.
    public record McpServerInfo(String id, String name, String url, String transport, String status) {}
    /**
     * A gateway tool; {@code server} names the MCPServer that offers it, empty from a gateway that does
     * not say. {@code perPerson} is true, in the gateway's shared list, for a tool of a server whose
     * calls carry the asking person's credential: whether a given person may use it is not in that list.
     * {@code workspace} is true for a tool of a server that reads or writes the crew's workspace: its
     * calls name the thread's folder.
     */
    public record ToolInfo(String name, String description, Object inputSchema, String server, boolean perPerson,
                           boolean workspace) {
        public ToolInfo(String name, String description, Object inputSchema) {
            this(name, description, inputSchema, "", false, false);
        }

        public ToolInfo(String name, String description, Object inputSchema, String server) {
            this(name, description, inputSchema, server, false, false);
        }

        public ToolInfo(String name, String description, Object inputSchema, String server, boolean perPerson) {
            this(name, description, inputSchema, server, perPerson, false);
        }
    }
    public record ToolCallResult(String toolName, boolean success, String result, String error) {}
}
