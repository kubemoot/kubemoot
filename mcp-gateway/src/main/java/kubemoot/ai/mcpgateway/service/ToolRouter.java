package kubemoot.ai.mcpgateway.service;

import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.stereotype.Service;
import reactor.core.publisher.Mono;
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
    /** The keys of a listed tool's {@code _meta}: its server, its name at that server, and whether the server lists per person. */
    public static final String META_SERVER = "kubemoot.ai/server";
    public static final String META_TOOL = "kubemoot.ai/tool";
    public static final String META_PER_PERSON = "kubemoot.ai/perPerson";
    private static final String NOTIFICATION_PREFIX = "notifications/";

    private final McpClientManager clientManager;
    private final MetaToolsService metaToolsService;

    public ToolRouter(
            McpClientManager clientManager,
            @Autowired(required = false) MetaToolsService metaToolsService) {
        this.clientManager = clientManager;
        this.metaToolsService = metaToolsService;
    }

    public Mono<McpMessage> handleRequest(McpMessage request) {
        return handleRequest(request, CallerScope.unrestricted());
    }

    /** As {@link #handleRequest(McpMessage)}, for a caller whose search and load tools show only {@code scope}'s tools. */
    public Mono<McpMessage> handleRequest(McpMessage request, CallerScope scope) {
        String method = request.method();

        if (method == null) {
            return Mono.just(McpMessage.error(request.id(), -32600, "Invalid request: missing method"));
        }

        if (method.startsWith(NOTIFICATION_PREFIX)) {
            // A notification has no reply: answering one with an error would be streamed to the client as a message.
            log.debug("Notification {} acknowledged", method);
            return Mono.empty();
        }

        return dispatch(method, request, scope);
    }

    private Mono<McpMessage> dispatch(String method, McpMessage request, CallerScope scope) {
        return switch (method) {
            case "initialize" -> handleInitialize(request);
            case "initialized" -> handleInitialized(request);
            case "tools/list" -> handleToolsList(request);
            case "tools/call" -> handleToolsCall(request, scope);
            case "resources/list" -> handleResourcesList(request);
            case "resources/read" -> handleResourcesRead(request);
            case "prompts/list" -> handlePromptsList(request);
            case "prompts/get" -> handlePromptsGet(request);
            default -> Mono.just(McpMessage.error(request.id(), -32601, "Method not found: " + method));
        };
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

    private Mono<McpMessage> handleToolsList(McpMessage request) {
        List<ToolInfo> own = clientManager.getAllTools();
        List<ToolInfo> exposed = ToolNames.exposed(own);
        List<Map<String, Object>> toolsList = new ArrayList<>(exposed.size());
        for (int i = 0; i < exposed.size(); i++) {
            toolsList.add(listed(exposed.get(i), own.get(i)));
        }

        // Add meta-tools if enabled
        if (metaToolsService != null) {
            metaToolsService.getMetaTools().forEach(tool -> toolsList.add(listed(tool, null)));
        }

        return Mono.just(McpMessage.response(request.id(), Map.of("tools", toolsList)));
    }

    /**
     * One tool of the list. A tool of a server also says, in {@code _meta}, which server offers it and
     * under what name that server knows it, so a client that reads only this list (the tool gateway's
     * clients do) can scope its tools by server as the REST list lets it.
     */
    private static Map<String, Object> listed(ToolInfo tool, ToolInfo own) {
        var out = new java.util.LinkedHashMap<String, Object>();
        out.put(FIELD_NAME, tool.name());
        out.put("description", tool.description() != null ? tool.description() : "");
        out.put("inputSchema", tool.inputSchema() != null ? tool.inputSchema() : Map.of());
        if (tool.annotations() != null) {
            out.put("annotations", tool.annotations());
        }
        if (own != null) {
            var meta = new java.util.LinkedHashMap<String, Object>();
            meta.put(META_SERVER, own.serverName());
            meta.put(META_TOOL, own.name());
            if (own.perPerson()) {
                meta.put(META_PER_PERSON, true);
            }
            out.put(FIELD_META, meta);
        }
        return out;
    }

    @SuppressWarnings("unchecked")
    private Mono<McpMessage> handleToolsCall(McpMessage request, CallerScope scope) {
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
            String result = metaToolsService.executeMetaTool(toolName, arguments, scope);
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
