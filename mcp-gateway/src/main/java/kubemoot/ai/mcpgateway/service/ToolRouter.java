package kubemoot.ai.mcpgateway.service;

import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.stereotype.Service;
import reactor.core.publisher.Mono;
import kubemoot.ai.mcpgateway.authz.Caller;
import kubemoot.ai.mcpgateway.authz.Refusal;
import kubemoot.ai.mcpgateway.authz.ToolCallAuthorizer;
import kubemoot.ai.mcpgateway.model.CallerIdentity;
import kubemoot.ai.mcpgateway.model.McpMessage;
import kubemoot.ai.mcpgateway.model.ToolInfo;

import java.util.ArrayList;
import java.util.List;
import java.util.Map;

@Service
public class ToolRouter {

    private static final Logger log = LoggerFactory.getLogger(ToolRouter.class);

    // JSON field constants
    private static final String FIELD_NAME = "name";
    private static final String FIELD_LIST_CHANGED = "listChanged";
    private static final String FIELD_ARGUMENTS = "arguments";
    private static final String FIELD_META = "_meta";

    /** The JSON-RPC error codes of a refused call: the HTTP status of the refusal, as the MCP endpoint cannot carry it. */
    static final int ERROR_UNAUTHENTICATED = -32001;
    static final int ERROR_FORBIDDEN = -32003;
    static final int ERROR_UNAVAILABLE = -32002;

    private final McpClientManager clientManager;
    private final MetaToolsService metaToolsService;
    private final ToolCallAuthorizer authorizer;

    public ToolRouter(
            McpClientManager clientManager,
            @Autowired(required = false) MetaToolsService metaToolsService,
            ToolCallAuthorizer authorizer) {
        this.clientManager = clientManager;
        this.metaToolsService = metaToolsService;
        this.authorizer = authorizer;
    }

    /**
     * Routes one MCP request. A tool call and a tool listing need the caller's ServiceAccount token
     * (the {@code Authorization} header of the message); the authorizer is the one {@code POST
     * /tools/{tool}/call} uses, so the two routes cannot differ.
     */
    public Mono<McpMessage> handleRequest(McpMessage request, String authorization) {
        String method = request.method();

        if (method == null) {
            return Mono.just(McpMessage.error(request.id(), -32600, "Invalid request: missing method"));
        }

        return switch (method) {
            case "initialize" -> handleInitialize(request);
            case "initialized" -> handleInitialized(request);
            case "tools/list" -> authorized(request, authorization, this::handleToolsList);
            case "tools/call" -> authorized(request, authorization, this::handleToolsCall);
            case "resources/list" -> handleResourcesList(request);
            case "resources/read" -> handleResourcesRead(request);
            case "prompts/list" -> handlePromptsList(request);
            case "prompts/get" -> handlePromptsGet(request);
            default -> Mono.just(McpMessage.error(request.id(), -32601, "Method not found: " + method));
        };
    }

    /** Identifies the caller, then runs the handler; a refusal is a JSON-RPC error that says why. */
    private Mono<McpMessage> authorized(McpMessage request, String authorization,
                                        java.util.function.BiFunction<McpMessage, Caller, Mono<McpMessage>> handler) {
        if (authorizer == null) {
            return Mono.just(refused(request, new Refusal(503, "refused: this gateway has no call authorizer")));
        }
        return authorizer.identifyAsync(authorization)
            .flatMap(caller -> handler.apply(request, caller))
            .onErrorResume(Refusal.class, refusal -> {
                log.warn("MCP {} refused ({}): {}", request.method(), refusal.status(), refusal.getMessage());
                return Mono.just(refused(request, refusal));
            });
    }

    private static McpMessage refused(McpMessage request, Refusal refusal) {
        int code = switch (refusal.status()) {
            case 401 -> ERROR_UNAUTHENTICATED;
            case 403 -> ERROR_FORBIDDEN;
            default -> ERROR_UNAVAILABLE;
        };
        return McpMessage.error(request.id(), code, refusal.getMessage());
    }

    private Mono<McpMessage> handleInitialize(McpMessage request) {
        log.info("Handling initialize request");

        Map<String, Object> result = Map.of(
            "protocolVersion", "2024-11-05",
            "capabilities", Map.of(
                "tools", Map.of(FIELD_LIST_CHANGED, true),
                "resources", Map.of("subscribe", false, FIELD_LIST_CHANGED, true),
                "prompts", Map.of(FIELD_LIST_CHANGED, true)
            ),
            "serverInfo", Map.of(
                FIELD_NAME, "kubemoot-mcp-gateway",
                "version", "0.1.0"
            )
        );

        return Mono.just(McpMessage.response(request.id(), result));
    }

    private Mono<McpMessage> handleInitialized(McpMessage request) {
        log.info("Client initialized");
        return Mono.just(McpMessage.response(request.id(), Map.of()));
    }

    private Mono<McpMessage> handleToolsList(McpMessage request, Caller caller) {
        List<ToolInfo> offered = authorizer.visible(caller, clientManager.getAllTools(), java.util.Set.of());
        List<ToolInfo> tools = new ArrayList<>(ToolNames.exposed(offered));

        // Add meta-tools if enabled
        if (metaToolsService != null) {
            tools.addAll(metaToolsService.getMetaTools());
        }

        List<Map<String, Object>> toolsList = tools.stream()
            .map(tool -> Map.<String, Object>of(
                FIELD_NAME, tool.name(),
                "description", tool.description() != null ? tool.description() : "",
                "inputSchema", tool.inputSchema() != null ? tool.inputSchema() : Map.of()
            ))
            .toList();

        return Mono.just(McpMessage.response(request.id(), Map.of("tools", toolsList)));
    }

    @SuppressWarnings("unchecked")
    private Mono<McpMessage> handleToolsCall(McpMessage request, Caller caller) {
        Map<String, Object> params = request.params();
        if (params == null || !params.containsKey(FIELD_NAME)) {
            return Mono.just(McpMessage.error(request.id(), -32602, "Invalid params: missing tool name"));
        }

        String toolName = (String) params.get(FIELD_NAME);
        Map<String, Object> arguments = params.get(FIELD_ARGUMENTS) instanceof Map ?
            (Map<String, Object>) params.get(FIELD_ARGUMENTS) : Map.of();

        log.info("Routing tool call: {}", toolName);

        // Check if it's a meta-tool
        if (metaToolsService != null && metaToolsService.isMetaTool(toolName)) {
            log.info("Executing meta-tool: {}", toolName);
            String result = metaToolsService.executeMetaTool(toolName, arguments);
            return Mono.just(McpMessage.response(request.id(), Map.of(
                "content", List.of(Map.of(
                    "type", "text",
                    "text", result
                ))
            )));
        }

        ToolResolution resolution = resolve(toolName);
        if (!resolution.isFound()) {
            return Mono.just(McpMessage.error(request.id(), -32602, resolution.failure()));
        }
        try {
            authorizer.authorize(caller, resolution.offeredBy().get(0), resolution.toolName(), arguments.keySet());
        } catch (Refusal refusal) {
            return Mono.error(refusal);
        }

        // Forward to the one server the tool came from, under the name that server knows it by
        McpMessage forwardRequest = McpMessage.toolsCall(request.id(), resolution.toolName(), arguments,
            params.get(FIELD_META));

        return clientManager.forwardRequest(resolution.serverId(), forwardRequest,
            CallerIdentity.from(params.get(FIELD_META)));
    }

    /**
     * A tool name from a client: a bare name one server offers, or the {@code server__tool} name this
     * endpoint listed where two servers offer one name. A bare name several servers offer is ambiguous
     * and not routed.
     */
    private ToolResolution resolve(String requested) {
        ToolResolution bare = clientManager.resolveTool(null, requested);
        if (bare.isFound() || bare.isAmbiguous()) {
            return bare;
        }
        return ToolNames.split(requested)
            .map(parts -> clientManager.resolveTool(parts[0], parts[1]))
            .orElse(bare);
    }

    private Mono<McpMessage> handleResourcesList(McpMessage request) {
        // For MVP, return empty list - resources aggregation can be added later
        return Mono.just(McpMessage.response(request.id(), Map.of("resources", List.of())));
    }

    private Mono<McpMessage> handleResourcesRead(McpMessage request) {
        return Mono.just(McpMessage.error(request.id(), -32601, "Resource reading not implemented"));
    }

    private Mono<McpMessage> handlePromptsList(McpMessage request) {
        // For MVP, return empty list - prompts aggregation can be added later
        return Mono.just(McpMessage.response(request.id(), Map.of("prompts", List.of())));
    }

    private Mono<McpMessage> handlePromptsGet(McpMessage request) {
        return Mono.just(McpMessage.error(request.id(), -32601, "Prompts not implemented"));
    }
}
