package ai.kubemoot.agent.mcp;

import ai.kubemoot.agent.util.Stopwatch;
import ai.kubemoot.agent.logging.LogContent;
import ai.kubemoot.agent.config.AgentProperties;
import ai.kubemoot.agent.gateway.GatewayClient;
import ai.kubemoot.agent.gateway.ToolProxy;
import ai.kubemoot.agent.requester.Caller;
import ai.kubemoot.agent.requester.Principal;
import ai.kubemoot.agent.requester.CallerScope;
import ai.kubemoot.agent.requester.Requester;
import ai.kubemoot.agent.requester.RequesterScope;
import com.fasterxml.jackson.databind.ObjectMapper;
import dev.langchain4j.agent.tool.ToolExecutionRequest;
import dev.langchain4j.agent.tool.ToolSpecification;
import dev.langchain4j.service.tool.ToolExecutor;
import io.modelcontextprotocol.client.McpClient;
import io.modelcontextprotocol.client.McpSyncClient;
import io.modelcontextprotocol.client.transport.HttpClientSseClientTransport;
import io.modelcontextprotocol.json.McpJsonMapper;
import io.modelcontextprotocol.json.jackson2.JacksonMcpJsonMapper;
import io.modelcontextprotocol.json.schema.jackson2.DefaultJsonSchemaValidator;
import io.modelcontextprotocol.spec.McpSchema;
import io.quarkus.runtime.annotations.RegisterForReflection;
import io.modelcontextprotocol.client.transport.HttpClientStreamableHttpTransport;
import io.modelcontextprotocol.spec.McpError;
import java.io.IOException;
import java.net.URI;
import java.net.http.HttpClient;
import java.util.Objects;
import java.util.ArrayList;
import java.util.Collections;
import java.util.HashMap;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

import jakarta.annotation.PostConstruct;
import jakarta.annotation.PreDestroy;
import jakarta.enterprise.context.ApplicationScoped;
import jakarta.inject.Inject;
import java.time.Duration;
import java.time.Instant;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.concurrent.ConcurrentHashMap;
import java.util.concurrent.atomic.AtomicReference;
import java.util.stream.Collectors;

/**
 * MCP client service for tool integration using LangChain4j's ToolSpecification/ToolExecutor.
 *
 * Supports two modes:
 * 1. Gateway mode (preferred): Connects to MCPGateway which aggregates all MCP servers
 * 2. Direct mode: Connects directly to individual MCP servers
 *
 * Gateway mode is enabled when kubemoot.gateway.enabled=true and a gateway endpoint is configured.
 *
 * Direct mode hands the MCP SDK its JSON mapper and schema validator rather than letting the SDK
 * find them with ServiceLoader, which the native image does not register. The MCP schema records
 * (McpSchema and its nested types) are registered for reflection so Jackson can read them in native.
 */
@ApplicationScoped
@RegisterForReflection(targets = McpSchema.class)
public class McpClientService {

    /** Between the text parts of one tool result; the tool gateway's REST answer uses the same. */
    private static final String TEXT_PART_SEPARATOR = "\n";

    private static final Logger log = LoggerFactory.getLogger(McpClientService.class);
    private static final ObjectMapper objectMapper = new ObjectMapper();
    /** JSON binding for the MCP SDK in direct mode: Jackson 2, the one Jackson Quarkus manages. */
    public static final McpJsonMapper MCP_JSON = new JacksonMcpJsonMapper(objectMapper);

    private final AgentProperties properties;
    private final McpToolSchema toolSchema = new McpToolSchema();
    private final Map<String, McpSyncClient> clients = new ConcurrentHashMap<>();
    private final Map<String, McpSchema.Tool> tools = new ConcurrentHashMap<>();
    // Gateway tools stored separately (from REST API, not MCP protocol), keyed by server and name
    // Never changed in place: a new list is swapped in whole, so a reader sees one list or the other.
    private final AtomicReference<Map<ToolRef, GatewayClient.ToolInfo>> gatewayTools =
            new AtomicReference<>(Map.of());
    private boolean gatewayMode = false;

    /** How long a loaded gateway tool list is trusted before an evaluation reads it again. */
    static final Duration TOOL_LIST_TTL = Duration.ofSeconds(60);
    /** How soon an empty tool list is read again: a server may be registering right now. */
    static final Duration EMPTY_TOOL_LIST_RETRY = Duration.ofSeconds(10);
    private volatile Instant gatewayToolsLoadedAt = Instant.EPOCH;

    /** How long one person's tool list from the gateway is used before the gateway is asked again. */
    static final Duration PERSON_TOOL_LIST_TTL = Duration.ofSeconds(60);
    /** How long a person's earlier list is still used when the gateway cannot answer a new ask. */
    static final Duration PERSON_TOOL_LIST_STALE = Duration.ofMinutes(5);
    /** The most person lists kept; the oldest go first. */
    static final int PERSON_TOOL_LISTS_MAX = 256;
    /** A person's list is the gateway's answer for this pair, which its credential broker vouched for. */
    private record PersonKey(String conversationId, String principalId) {}
    private record PersonList(List<GatewayClient.ToolInfo> tools, Instant at) {}
    private final Map<PersonKey, PersonList> personLists = new ConcurrentHashMap<>();

    @Inject
    GatewayClient gatewayClient;

    public McpClientService(AgentProperties properties) {
        this.properties = properties;
    }

    @PostConstruct
    public void initialize() {
        String gatewayEndpoint = getGatewayEndpoint();
        boolean gatewayEnabled = isGatewayEnabled();

        log.info("Gateway config: enabled={}, endpoint={}, gatewayClient={}",
                gatewayEnabled, gatewayEndpoint, gatewayClient != null);

        if (gatewayEnabled && gatewayEndpoint != null && !gatewayEndpoint.isEmpty()) {
            log.info("Gateway mode enabled, using REST API to gateway at: {}", gatewayEndpoint);
            gatewayMode = true;
            loadToolsFromGateway();
        } else {
            var serverConfigs = properties.mcpServers().orElse(List.of());
            log.info("Direct mode: initializing MCP client with {} servers", serverConfigs.size());
            for (var config : serverConfigs) {
                try {
                    connectToServer(config);
                } catch (Exception e) {
                    log.warn("Failed to connect to MCP server {}: {}", config.name(), LogContent.reason(e));
                }
            }
        }
        int totalTools = gatewayMode ? gatewayTools.get().size() : tools.size();
        log.info("MCP client initialized: {} servers, {} tools, gateway={}",
                clients.size(), totalTools, gatewayMode);
    }

    private void loadToolsFromGateway() {
        if (gatewayClient == null || !gatewayClient.isConfigured()) {
            log.error("Gateway mode enabled but GatewayClient is not available. " +
                    "Check that kubemoot.gateway.enabled=true is set correctly.");
            return;
        }

        try {
            var toolsList = gatewayClient.listTools();
            gatewayToolsLoadedAt = Stopwatch.monotonicNow();
            if (toolsList != null) {
                toolsList.forEach(tool -> log.debug("Loaded gateway tool: {}", tool.name()));
                gatewayTools.set(byRef(toolsList));
                log.info("Loaded {} tools from gateway via REST API", gatewayTools.get().size());
            } else {
                log.warn("Gateway returned null tool list");
            }
        } catch (Exception e) {
            log.error("Failed to load tools from gateway: {}", LogContent.reason(e));
        }
    }

    /**
     * Re-read the gateway's tool list when it is older than {@link #TOOL_LIST_TTL}, or than
     * {@link #EMPTY_TOOL_LIST_RETRY} while it is empty,
     * so a tool server registered or restarted with other tools after this agent started is
     * used without a restart. Returns true when a tool was added or removed, or a tool's
     * description or input schema changed. An empty or failed read keeps the tools already
     * known: the gateway client answers an error with an empty list.
     */
    public boolean refreshGatewayToolsIfStale() {
        return refreshGatewayToolsIfStale(Stopwatch.monotonicNow());
    }

    boolean refreshGatewayToolsIfStale(Instant now) {
        return isGatewayToolListStale(now) && readGatewayTools(now);
    }

    /**
     * Re-read the gateway's tool list now, whatever its age: for a caller that knows the list it holds
     * is not enough, such as a turn whose declared tools are not on it because the gateway could not
     * answer, or had not yet got them, when the list was read. Returns as
     * {@link #refreshGatewayToolsIfStale()} does.
     */
    public boolean reloadGatewayTools() {
        return readGatewayTools(Stopwatch.monotonicNow());
    }

    private boolean readGatewayTools(Instant now) {
        if (!canReadGateway()) {
            return false;
        }
        List<GatewayClient.ToolInfo> fresh;
        try {
            fresh = gatewayClient.listTools();
        } catch (RuntimeException e) {
            log.warn("Gateway tool list refresh failed: {}", LogContent.reason(e));
            return false;
        }
        gatewayToolsLoadedAt = now;
        return fresh != null && !fresh.isEmpty() && replaceGatewayTools(fresh);
    }

    private boolean canReadGateway() {
        return gatewayMode && gatewayClient != null && gatewayClient.isConfigured();
    }

    private boolean isGatewayToolListStale(Instant now) {
        var trustedFor = gatewayTools.get().isEmpty() ? EMPTY_TOOL_LIST_RETRY : TOOL_LIST_TTL;
        return !now.isBefore(gatewayToolsLoadedAt.plus(trustedFor));
    }

    /** Replace the known gateway tools with a non-empty fresh list; true when anything differs. */
    private boolean replaceGatewayTools(List<GatewayClient.ToolInfo> fresh) {
        var freshByRef = byRef(fresh);
        if (freshByRef.equals(gatewayTools.getAndSet(freshByRef))) {
            return false;
        }
        log.info("Gateway tool list changed: now {} tools", freshByRef.size());
        return true;
    }

    private static Map<ToolRef, GatewayClient.ToolInfo> byRef(List<GatewayClient.ToolInfo> listed) {
        var byRef = new HashMap<ToolRef, GatewayClient.ToolInfo>();
        listed.forEach(tool -> byRef.put(ToolCatalog.refOf(tool), tool));
        return Collections.unmodifiableMap(byRef);
    }

    private String getGatewayEndpoint() {
        return properties.gateway().endpoint().orElse("");
    }

    private boolean isGatewayEnabled() {
        return properties.gateway().enabled();
    }

    private void connectToServer(AgentProperties.McpServer config) {
        if (config.endpoint() == null || config.endpoint().isEmpty()) {
            log.warn("Skipping MCP server {} - no endpoint configured", config.name());
            return;
        }

        log.info("Connecting to MCP server: {} at {}", config.name(), config.endpoint());

        var transport = HttpClientSseClientTransport.builder(config.endpoint())
                .customizeClient(builder -> builder.connectTimeout(Duration.ofSeconds(30)))
                .jsonMapper(MCP_JSON)
                .build();
        var client = McpClient.sync(transport)
                .requestTimeout(Duration.ofSeconds(60))
                .jsonSchemaValidator(new DefaultJsonSchemaValidator(objectMapper))
                .build();

        client.initialize();
        log.debug("MCP server {} initialized", config.name());

        var toolsResult = client.listTools();
        var serverEnabledTools = config.enabledTools().orElse(List.of());
        var serverDisabledTools = config.disabledTools().orElse(List.of());

        for (var tool : toolsResult.tools()) {
            if (isServerToolAllowed(tool.name(), serverEnabledTools, serverDisabledTools)) {
                tools.put(config.name() + "." + tool.name(), tool);
            }
        }

        clients.put(config.name(), client);
        log.info("Connected to MCP server {}: {} tools", config.name(), toolsResult.tools().size());
    }

    @PreDestroy
    public void shutdown() {
        clients.values().forEach(client -> {
            try { client.close(); } catch (Exception e) { /* ignore */ }
        });
    }

    public ToolResult callTool(String toolName, Map<String, Object> arguments) {
        if (gatewayMode) {
            var ref = agentCatalog().find(toolName).map(ToolCatalog.Exposed::ref)
                    .orElseGet(() -> new ToolRef("", toolName));
            return callToolViaGateway(ref, toolName, arguments);
        }

        String serverName;
        String actualToolName;

        int dotIndex = toolName.indexOf('.');
        if (dotIndex > 0) {
            serverName = toolName.substring(0, dotIndex);
            actualToolName = toolName.substring(dotIndex + 1);
        } else {
            serverName = findServerForTool(toolName);
            actualToolName = toolName;
        }

        var client = clients.get(serverName);
        if (client == null) {
            return new ToolResult(toolName, false, null, "Server not connected: " + serverName);
        }

        log.debug("Calling tool {} on server {}", actualToolName, serverName);
        var request = McpSchema.CallToolRequest.builder(actualToolName)
                .arguments(arguments);
        var meta = mergeMeta(null, callMeta(actualToolName, false));
        if (!meta.isEmpty()) {
            request.meta(meta);
        }
        var result = client.callTool(request.build());
        return toToolResult(toolName, result);
    }

    /**
     * Map an MCP tool result to a {@link ToolResult}: its text ({@link #textOf}) is the
     * result, or the error when the server marks the call failed. An absent
     * {@code isError} means success, as the MCP spec defines it.
     */
    static ToolResult toToolResult(String toolName, McpSchema.CallToolResult result) {
        String content = textOf(result);
        boolean failed = Boolean.TRUE.equals(result.isError());
        return new ToolResult(toolName, !failed, content, failed ? content : null);
    }

    /**
     * Every text part of a tool result in order, joined by {@link #TEXT_PART_SEPARATOR} as the tool
     * gateway joins them; parts that are not text are skipped. Null when no part is text.
     */
    static String textOf(McpSchema.CallToolResult result) {
        if (result.content() == null) {
            return null;
        }
        var parts = result.content().stream()
                .filter(McpSchema.TextContent.class::isInstance)
                .map(part -> ((McpSchema.TextContent) part).text())
                .filter(Objects::nonNull)
                .toList();
        return parts.isEmpty() ? null : String.join(TEXT_PART_SEPARATOR, parts);
    }

    /**
     * The MCP {@code _meta} of a call to {@code toolName}: the requester of the running turn, for a
     * tool that uses the workspace the thread's key prefix, and the turn's conversation and
     * principal ids. The runtime sets every entry; the caller's keys win, and the model's
     * arguments never reach {@code _meta}.
     */
    private static Map<String, Object> callMeta(String toolName, boolean usesWorkspace) {
        var meta = mergeMeta(requesterMeta(), WorkspaceScope.metaFor(toolName, usesWorkspace));
        return mergeMeta(meta, callerMeta());
    }

    /** The conversation and principal ids of the running turn, empty when it has no caller. */
    private static Map<String, Object> callerMeta() {
        return CallerScope.current()
                .<Map<String, Object>>map(Caller::toolMeta)
                .orElse(Map.of());
    }

    /** The MCP {@code _meta} of a tool call: the requester of the running turn, empty when it has none. */
    private static Map<String, Object> requesterMeta() {
        return RequesterScope.current()
                .<Map<String, Object>>map(Requester::toolMeta)
                .orElse(Map.of());
    }

    /** {@code existing} {@code _meta} entries with the requester's added; the requester's keys win. */
    static Map<String, Object> mergeMeta(Map<String, Object> existing, Map<String, Object> requester) {
        var merged = new LinkedHashMap<String, Object>();
        if (existing != null) {
            merged.putAll(existing);
        }
        merged.putAll(requester);
        return merged;
    }

    /**
     * Calls the tool on its own server: the gateway routes a call that names a server to that server
     * only. A tool the gateway did not say a server for goes by its bare name, which the gateway
     * routes only when exactly one server offers it.
     */
    private ToolResult callToolViaGateway(ToolRef ref, String reportedName, Map<String, Object> arguments) {
        if (gatewayClient == null || !gatewayClient.isConfigured()) {
            return new ToolResult(reportedName, false, null, "Gateway client not available");
        }

        log.debug("Calling tool {} via gateway REST API", reportedName);

        try {
            var listed = gatewayTools.get().get(ref);
            var meta = callMeta(ref.name(), listed != null && listed.workspace());
            var result = ref.hasServer()
                    ? gatewayClient.callTool(ref.server(), ref.name(), arguments, meta)
                    : gatewayClient.callTool(ref.name(), arguments, meta);
            if (result == null) {
                return new ToolResult(reportedName, false, null, "Gateway returned null response");
            }
            return new ToolResult(reportedName, result.success(), result.result(), result.error());
        } catch (Exception e) {
            log.error("Gateway tool call failed: {}", LogContent.reason(e));
            return new ToolResult(reportedName, false, null, "Gateway error: " + e.getMessage());
        }
    }

    /** The one server that offers the bare tool name; a name several servers offer is refused, not guessed. */
    private String findServerForTool(String toolName) {
        var owners = tools.keySet().stream()
                .filter(key -> key.endsWith("." + toolName))
                .map(key -> key.substring(0, key.indexOf('.')))
                .distinct().sorted().toList();
        if (owners.isEmpty()) {
            throw new IllegalArgumentException("Tool not found: " + toolName);
        }
        if (owners.size() > 1) {
            throw new IllegalArgumentException("Tool " + toolName + " is offered by several servers ("
                    + String.join(", ", owners) + "); name one as <server>." + toolName);
        }
        return owners.getFirst();
    }

    public List<ToolInfo> listTools() {
        if (gatewayMode) {
            return catalog(List.of(), List.of()).exposed().values().stream()
                    .map(e -> new ToolInfo(e.modelName(), e.info().description(), e.info().inputSchema()))
                    .toList();
        }
        return tools.entrySet().stream()
                .map(e -> new ToolInfo(e.getKey(), e.getValue().description(), e.getValue().inputSchema()))
                .toList();
    }

    public Map<String, Boolean> healthCheck() {
        if (gatewayMode) {
            return Map.of("gateway", gatewayClient != null && gatewayClient.isConfigured() && !gatewayTools.get().isEmpty());
        }
        return clients.keySet().stream().collect(Collectors.toMap(k -> k, k -> true));
    }

    public boolean isGatewayMode() {
        return gatewayMode;
    }

    /**
     * Where this agent's tools come from, and why that source could not supply them when it
     * could not: the gateway's address and its last read error, or the connected direct servers.
     */
    public String describeToolSource() {
        if (!gatewayMode) {
            return clients.isEmpty() ? "no MCP server is connected"
                    : "MCP servers " + String.join(", ", clients.keySet());
        }
        if (gatewayClient == null || !gatewayClient.isConfigured()) {
            return "the MCP gateway (no address configured)";
        }
        var source = "the MCP gateway at " + gatewayClient.endpoint();
        return gatewayClient.lastListError().map(error -> source + " (" + error + ")").orElse(source);
    }

    /**
     * Build LangChain4j ToolSpecification/ToolExecutor pairs for all registered tools.
     * Applies enabledTools/disabledTools filtering.
     */
    public Map<ToolSpecification, ToolExecutor> getToolSpecifications() {
        var enabled = properties.enabledTools().orElse(List.of());
        var disabled = properties.disabledTools().orElse(List.of());
        var result = new LinkedHashMap<ToolSpecification, ToolExecutor>();

        if (gatewayMode) {
            return gatewaySpecifications(gatewayTools.get().values());
        } else {
            for (var entry : tools.entrySet()) {
                if (!isServerToolAllowed(entry.getKey(), enabled, disabled)) continue;
                var spec = buildToolSpec(entry.getKey(), entry.getValue().description(), entry.getValue().inputSchema());
                result.put(spec, createToolExecutor(entry.getKey()));
            }
        }

        return result;
    }

    /**
     * The tool specifications of an agent that serves one person: what the gateway offers that person,
     * less what the agent does not declare. A turn with no person, or one in direct mode, gets
     * {@link #getToolSpecifications()}. The gateway does not offer a person a tool they cannot use, so
     * none is offered here and none is named to the model.
     */
    public Map<ToolSpecification, ToolExecutor> getToolSpecifications(Caller caller) {
        return getToolSpecifications(caller, Stopwatch.monotonicNow());
    }

    Map<ToolSpecification, ToolExecutor> getToolSpecifications(Caller caller, Instant now) {
        if (!servesPerson(caller)) {
            return getToolSpecifications();
        }
        return gatewaySpecifications(personToolList(caller, now));
    }

    /** True when tools are listed for this caller: a gateway, and a person a door verified for the conversation. */
    public boolean servesPerson(Caller caller) {
        return gatewayMode && caller != null && notBlank(caller.conversationId()) && isVerifiedPerson(caller.principal());
    }

    /** A principal a door verified: it has an id, and is not the anonymous kind. */
    private static boolean isVerifiedPerson(Principal principal) {
        return principal != null && notBlank(principal.id()) && !Principal.KIND_ANONYMOUS.equals(principal.kind());
    }

    private static boolean notBlank(String value) {
        return value != null && !value.isBlank();
    }

    /**
     * The gateway's tool list for this person, kept for {@link #PERSON_TOOL_LIST_TTL}. When the gateway
     * cannot answer, the person's own earlier list is used while it is under {@link #PERSON_TOOL_LIST_STALE}
     * old; with none, the shared list less every tool of a server that lists per person, since whether this
     * person may use those is unknown. Another person's list is never a candidate: the key is the pair.
     */
    private List<GatewayClient.ToolInfo> personToolList(Caller caller, Instant now) {
        var key = new PersonKey(caller.conversationId(), caller.principal().id());
        var held = personLists.get(key);
        if (held != null && now.isBefore(held.at().plus(PERSON_TOOL_LIST_TTL))) {
            return held.tools();
        }
        var fetched = canReadGateway() ? gatewayClient.listToolsFor(key.conversationId(), key.principalId())
                : java.util.Optional.<List<GatewayClient.ToolInfo>>empty();
        if (fetched.isPresent()) {
            rememberPersonList(key, new PersonList(fetched.get(), now));
            return fetched.get();
        }
        if (held != null && now.isBefore(held.at().plus(PERSON_TOOL_LIST_STALE))) {
            return held.tools();
        }
        log.warn("The gateway could not list this person's tools; offering only the tools that are the same for everyone");
        return gatewayTools.get().values().stream().filter(tool -> !tool.perPerson()).toList();
    }

    private void rememberPersonList(PersonKey key, PersonList list) {
        personLists.put(key, list);
        while (personLists.size() > PERSON_TOOL_LISTS_MAX) {
            personLists.entrySet().stream().min(java.util.Comparator.comparing(e -> e.getValue().at()))
                    .ifPresent(oldest -> personLists.remove(oldest.getKey()));
        }
    }

    /** The specifications for what the gateway {@code offered}, with the agent's enabledTools and disabledTools applied. */
    private Map<ToolSpecification, ToolExecutor> gatewaySpecifications(java.util.Collection<GatewayClient.ToolInfo> offered) {
        var catalog = ToolCatalog.build(offered, properties.enabledTools().orElse(List.of()),
                properties.disabledTools().orElse(List.of()));
        warnAmbiguous(catalog);
        var result = new LinkedHashMap<ToolSpecification, ToolExecutor>();
        for (var exposed : catalog.exposed().values()) {
            var spec = buildToolSpec(exposed.modelName(), exposed.info().description(), exposed.info().inputSchema());
            result.put(spec, createGatewayExecutor(exposed.ref(), exposed.modelName()));
        }
        if (result.size() != offered.size()) {
            log.info("Tool filtering: {} of {} gateway tools registered", result.size(), offered.size());
        }
        return result;
    }

    private ToolSpecification buildToolSpec(String name, String description, Object inputSchema) {
        var builder = ToolSpecification.builder()
                .name(name)
                .description(description != null ? description : "");

        applyInputSchema(builder, name, inputSchema);

        return builder.build();
    }

    private void applyInputSchema(ToolSpecification.Builder builder, String name, Object inputSchema) {
        try {
            var parameters = toolSchema.parameters(name, inputSchema);
            if (parameters != null) {
                builder.parameters(parameters);
            }
        } catch (Exception e) {
            log.debug("Failed to parse input schema for tool {}: {}", name, LogContent.reason(e));
        }
    }

    /** The tools the gateway offers this agent, by the name its model sees. */
    private ToolCatalog catalog(List<String> enabled, List<String> disabled) {
        return ToolCatalog.build(gatewayTools.get().values(), enabled, disabled);
    }

    private ToolCatalog agentCatalog() {
        return catalog(properties.enabledTools().orElse(List.of()), properties.disabledTools().orElse(List.of()));
    }

    /**
     * The declared forms the gateway's tools satisfy (each tool's bare name and its {@code server/tool}),
     * so an agent's declaration is checked against what it is given whichever way it was written.
     */
    public java.util.Set<String> offeredDeclarations() {
        return gatewayMode ? agentCatalog().declarations() : java.util.Set.of();
    }

    /**
     * The bare {@code enabledTools} entries that several servers offer, each with those servers. None is
     * offered to the model: the agent must name a server as {@code <server>/<tool>}.
     */
    public Map<String, List<String>> ambiguousDeclarations() {
        return gatewayMode ? agentCatalog().ambiguous() : Map.of();
    }

    private void warnAmbiguous(ToolCatalog catalog) {
        catalog.ambiguous().forEach((entry, servers) -> log.warn(
                "enabledTools entry {} is offered by several servers ({}) and is not offered to the model; "
                        + "name one as <server>/{}", entry, String.join(", ", servers), entry));
    }

    private ToolExecutor createToolExecutor(String toolName) {
        return executor(args -> callTool(toolName, args));
    }

    /** An executor that calls the tool on its own server, whatever name the model sees it by. */
    private ToolExecutor createGatewayExecutor(ToolRef ref, String modelName) {
        return executor(args -> callToolViaGateway(ref, modelName, args));
    }

    private ToolExecutor executor(java.util.function.Function<Map<String, Object>, ToolResult> call) {
        return (request, memoryId) -> {
            try {
                Map<String, Object> args = objectMapper.readValue(
                        request.arguments(),
                        new com.fasterxml.jackson.core.type.TypeReference<>() {});
                var result = call.apply(args);
                if (!result.success()) {
                    return "{\"error\": \"" + escape(result.error()) + "\"}";
                }
                return result.result() != null ? result.result() : "{\"success\": true}";
            } catch (Exception e) {
                return "{\"error\": \"" + escape(e.getMessage()) + "\"}";
            }
        };
    }

    /** The one enable/disable rule: an empty enabled list allows every tool not disabled. */
    public static boolean isServerToolAllowed(String toolName, List<String> enabled, List<String> disabled) {
        if (!enabled.isEmpty() && !enabled.contains(toolName)) {
            return false;
        }
        return !disabled.contains(toolName);
    }

    private static String escape(String text) {
        if (text == null) return "";
        return text.replace("\\", "\\\\").replace("\"", "\\\"")
                .replace("\n", "\\n").replace("\r", "\\r").replace("\t", "\\t");
    }

    public record ToolResult(String toolName, boolean success, String result, String error) {}
    public record ToolInfo(String name, String description, Object inputSchema) {}

    /**
     * The agent's tools through the tool gateway's proxy: MCP over streamable HTTP at {@code /mcp}, with the
     * agent's projected ServiceAccount token on every request. The proxy lists only the tools the agent's
     * account may use and refuses any other, so what the agent is offered and what it may call are one
     * answer, given by the proxy. The token is read from its file for each request, because the kubelet
     * renews it in place. A refused call comes back as a tool error the agent can report, never as an
     * exception.
     */
    public static final class ProxyTools implements ToolProxy {

        private static final Logger plog = LoggerFactory.getLogger(ProxyTools.class);
        private static final Duration CONNECT_TIMEOUT = Duration.ofSeconds(10);
        private static final Duration REQUEST_TIMEOUT = Duration.ofSeconds(30);
        private static final String SERVER_KEY = "kubemoot.ai/server";
        private static final String TOOL_KEY = "kubemoot.ai/tool";
        private static final String PER_PERSON_KEY = "kubemoot.ai/perPerson";
        private static final String WORKSPACE_KEY = "kubemoot.ai/workspace";
        /** Joins a server and a tool in the name the gateway lists when two servers offer one name. */
        private static final String SEPARATOR = "__";

        private final URI endpoint;
        private final ToolProxy.TokenSource token;
        /** The token for calls between crews, or null when the agent has none. */
        private final ToolProxy.TokenSource crewToken;
        private final ObjectMapper mapper;
        /** Shared by the calls in flight; a failed call retires it without cutting off the others. */
        private final SharedSession<McpSyncClient> sessions = new SharedSession<>(this::connect, ProxyTools::closeQuietly);
        /** The name the gateway lists each tool by, from the last list: a call is made under that name. */
        private final Map<String, String> listedNames = new ConcurrentHashMap<>();

        public ProxyTools(String endpoint, ToolProxy.TokenSource token, ObjectMapper mapper) {
            this(endpoint, token, null, mapper);
        }

        /** As above, also presenting the crew's token on each request, for a server that takes it. */
        public ProxyTools(String endpoint, ToolProxy.TokenSource token, ToolProxy.TokenSource crewToken,
                          ObjectMapper mapper) {
            this.endpoint = URI.create(endpoint);
            this.token = token;
            this.crewToken = crewToken;
            this.mapper = mapper;
        }

        /** The tools the proxy lists for this agent, each with its server and its name at that server. */
        @Override
        public List<GatewayClient.ToolInfo> list() {
            var out = new ArrayList<GatewayClient.ToolInfo>();
            try (var lease = sessions.acquire()) {
                try {
                    String cursor = null;
                    do {
                        var page = cursor == null ? lease.session().listTools() : lease.session().listTools(cursor);
                        for (var tool : page.tools()) {
                            out.add(toolInfo(tool));
                        }
                        cursor = page.nextCursor();
                    } while (cursor != null);
                } catch (RuntimeException e) {
                    lease.failed();
                    throw e;
                }
            }
            return out;
        }

        private GatewayClient.ToolInfo toolInfo(McpSchema.Tool tool) {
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
            boolean workspace = Boolean.TRUE.equals(meta.get(WORKSPACE_KEY));
            return new GatewayClient.ToolInfo(name, tool.description() == null ? "" : tool.description(),
                    tool.inputSchema(), server, perPerson, workspace);
        }

        private static String key(String server, String name) {
            return server + '\u0000' + name;
        }

        /** Calls the tool under the name the proxy lists it by. A refusal or a failure is the result's error. */
        @Override
        public GatewayClient.ToolCallResult call(String server, String toolName, Map<String, Object> arguments, Map<String, Object> meta) {
            String listed = listedNames.getOrDefault(key(server == null ? "" : server, toolName), toolName);
            var request = McpSchema.CallToolRequest.builder(listed).arguments(arguments == null ? Map.of() : arguments);
            if (meta != null && !meta.isEmpty()) {
                request.meta(meta);
            }
            try (var lease = sessions.acquire()) {
                return callOn(lease, toolName, request.build());
            } catch (RuntimeException e) {
                return unreachable(toolName, e);
            }
        }

        private GatewayClient.ToolCallResult callOn(SharedSession<McpSyncClient>.Lease lease, String toolName,
                                                    McpSchema.CallToolRequest request) {
            try {
                return toResult(toolName, lease.session().callTool(request));
            } catch (McpError refused) {
                // The proxy answers a tool the account may not use like a tool that does not exist.
                plog.warn("The tool gateway refused tool {}: {}", toolName, LogContent.reason(refused));
                return new GatewayClient.ToolCallResult(toolName, false, null,
                        "The tool gateway refused " + toolName + " for this agent: " + refused.getMessage());
            } catch (RuntimeException e) {
                lease.failed();
                return unreachable(toolName, e);
            }
        }

        private static GatewayClient.ToolCallResult unreachable(String toolName, RuntimeException e) {
            plog.warn("The tool gateway could not be reached for tool {}: {}", toolName, LogContent.reason(e));
            return new GatewayClient.ToolCallResult(toolName, false, null,
                    "The tool gateway did not accept the call to " + toolName + ": " + describe(e));
        }

        private static String describe(RuntimeException e) {
            String message = e.getMessage();
            return message == null || message.isBlank() ? e.getClass().getSimpleName() : message;
        }

        private static GatewayClient.ToolCallResult toResult(String toolName, McpSchema.CallToolResult result) {
            String content = textOf(result);
            boolean failed = Boolean.TRUE.equals(result.isError());
            return new GatewayClient.ToolCallResult(toolName, !failed, content, failed ? content : null);
        }

        private McpSyncClient connect() {
            var transport = HttpClientStreamableHttpTransport
                    .builder(endpoint.getScheme() + "://" + endpoint.getAuthority())
                    .endpoint(endpoint.getPath().isEmpty() ? "/mcp" : endpoint.getPath())
                    // HTTP/1.1: the proxy is not asked to upgrade a plain connection.
                    .customizeClient(builder -> builder.version(HttpClient.Version.HTTP_1_1).connectTimeout(CONNECT_TIMEOUT))
                    .httpRequestCustomizer((request, method, uri, body, context) -> {
                        request.header("Authorization", bearer());
                        crewTokenValue().ifPresent(value -> request.header(GatewayClient.CREW_TOKEN_HEADER, value));
                    })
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

        /** The crew's token as its file holds it now; none when the agent has no file or it cannot be read. */
        private java.util.Optional<String> crewTokenValue() {
            if (crewToken == null) {
                return java.util.Optional.empty();
            }
            try {
                String value = crewToken.read().strip();
                return value.isEmpty() ? java.util.Optional.empty() : java.util.Optional.of(value);
            } catch (IOException e) {
                return java.util.Optional.empty();
            }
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

        private static void closeQuietly(McpSyncClient c) {
            try {
                c.close();
            } catch (RuntimeException e) {
                plog.debug("Closing the tool gateway client failed: {}", LogContent.reason(e));
            }
        }
    }
}
