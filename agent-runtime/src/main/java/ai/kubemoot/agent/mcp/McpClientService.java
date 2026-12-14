package ai.kubemoot.agent.mcp;

import ai.kubemoot.agent.util.Stopwatch;
import ai.kubemoot.agent.logging.LogContent;
import ai.kubemoot.agent.config.AgentProperties;
import ai.kubemoot.agent.gateway.GatewayClient;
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
import java.io.IOException;
import java.net.URI;
import java.net.http.HttpClient;
import java.util.ArrayList;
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

    private static final Logger log = LoggerFactory.getLogger(McpClientService.class);
    private static final ObjectMapper objectMapper = new ObjectMapper();
    /** JSON binding for the MCP SDK in direct mode: Jackson 2, the one Jackson Quarkus manages. */
    public static final McpJsonMapper MCP_JSON = new JacksonMcpJsonMapper(objectMapper);

    private final AgentProperties properties;
    private final Map<String, McpSyncClient> clients = new ConcurrentHashMap<>();
    private final Map<String, McpSchema.Tool> tools = new ConcurrentHashMap<>();
    // Gateway tools stored separately (from REST API, not MCP protocol), keyed by server and name
    private final Map<ToolRef, GatewayClient.ToolInfo> gatewayTools = new ConcurrentHashMap<>();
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
        int totalTools = gatewayMode ? gatewayTools.size() : tools.size();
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
                for (var tool : toolsList) {
                    gatewayTools.put(ToolCatalog.refOf(tool), tool);
                    log.debug("Loaded gateway tool: {}", tool.name());
                }
                log.info("Loaded {} tools from gateway via REST API", gatewayTools.size());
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
        if (!canReadGateway() || !isGatewayToolListStale(now)) {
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
        var trustedFor = gatewayTools.isEmpty() ? EMPTY_TOOL_LIST_RETRY : TOOL_LIST_TTL;
        return !now.isBefore(gatewayToolsLoadedAt.plus(trustedFor));
    }

    /** Replace the known gateway tools with a non-empty fresh list; true when anything differs. */
    private boolean replaceGatewayTools(List<GatewayClient.ToolInfo> fresh) {
        var freshByRef = new LinkedHashMap<ToolRef, GatewayClient.ToolInfo>();
        fresh.forEach(tool -> freshByRef.put(ToolCatalog.refOf(tool), tool));
        if (freshByRef.equals(gatewayTools)) {
            return false;
        }
        gatewayTools.keySet().retainAll(freshByRef.keySet());
        gatewayTools.putAll(freshByRef);
        log.info("Gateway tool list changed: now {} tools", gatewayTools.size());
        return true;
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
        var meta = mergeMeta(null, callMeta(actualToolName));
        if (!meta.isEmpty()) {
            request.meta(meta);
        }
        var result = client.callTool(request.build());
        return toToolResult(toolName, result);
    }

    /**
     * Map an MCP tool result to a {@link ToolResult}: the first text content is the
     * result, or the error when the server marks the call failed. An absent
     * {@code isError} means success, as the MCP spec defines it.
     */
    static ToolResult toToolResult(String toolName, McpSchema.CallToolResult result) {
        String content = null;
        if (result.content() != null && !result.content().isEmpty()
                && result.content().getFirst() instanceof McpSchema.TextContent tc) {
            content = tc.text();
        }
        boolean failed = Boolean.TRUE.equals(result.isError());
        return new ToolResult(toolName, !failed, content, failed ? content : null);
    }

    /**
     * The MCP {@code _meta} of a call to {@code toolName}: the requester of the running turn, for a
     * tool that reads stored tool results the thread's key prefix, and the turn's conversation and
     * principal ids. The runtime sets every entry; the caller's keys win, and the model's
     * arguments never reach {@code _meta}.
     */
    private static Map<String, Object> callMeta(String toolName) {
        var meta = mergeMeta(requesterMeta(), WorkspaceScope.metaFor(toolName));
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
            var meta = callMeta(ref.name());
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
            return Map.of("gateway", gatewayClient != null && gatewayClient.isConfigured() && !gatewayTools.isEmpty());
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
            return gatewaySpecifications(gatewayTools.values());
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
        return gatewayTools.values().stream().filter(tool -> !tool.perPerson()).toList();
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
        if (inputSchema == null) {
            return;
        }
        try {
            String schemaJson = objectMapper.writeValueAsString(inputSchema);
            var schemaNode = objectMapper.readTree(schemaJson);

            // Parse JSON Schema properties into LangChain4j JsonObjectSchema
            if (schemaNode.has("properties")) {
                builder.parameters(buildObjectSchema(schemaNode));
            }
        } catch (Exception e) {
            log.debug("Failed to parse input schema for tool {}: {}", name, LogContent.reason(e));
        }
    }

    private dev.langchain4j.model.chat.request.json.JsonObjectSchema buildObjectSchema(
            com.fasterxml.jackson.databind.JsonNode schemaNode) {
        var schemaBuilder = dev.langchain4j.model.chat.request.json.JsonObjectSchema.builder();
        addStringProperties(schemaBuilder, schemaNode.get("properties"));
        var requiredList = parseRequired(schemaNode);
        if (!requiredList.isEmpty()) {
            schemaBuilder.required(requiredList);
        }
        return schemaBuilder.build();
    }

    private void addStringProperties(
            dev.langchain4j.model.chat.request.json.JsonObjectSchema.Builder schemaBuilder,
            com.fasterxml.jackson.databind.JsonNode propsNode) {
        var propIterator = propsNode.fields();
        while (propIterator.hasNext()) {
            var prop = propIterator.next();
            String paramName = prop.getKey();
            var paramNode = prop.getValue();
            String paramDesc = paramNode.has("description") ? paramNode.get("description").asText() : "";
            schemaBuilder.addStringProperty(paramName, paramDesc);
        }
    }

    private List<String> parseRequired(com.fasterxml.jackson.databind.JsonNode schemaNode) {
        var requiredList = new java.util.ArrayList<String>();
        var requiredNode = schemaNode.has("required") ? schemaNode.get("required") : null;
        if (requiredNode != null && requiredNode.isArray()) {
            requiredNode.forEach(n -> requiredList.add(n.asText()));
        }
        return requiredList;
    }

    /** The tools the gateway offers this agent, by the name its model sees. */
    private ToolCatalog catalog(List<String> enabled, List<String> disabled) {
        return ToolCatalog.build(gatewayTools.values(), enabled, disabled);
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
}
