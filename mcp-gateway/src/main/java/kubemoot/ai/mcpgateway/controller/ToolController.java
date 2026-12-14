package kubemoot.ai.mcpgateway.controller;

import kubemoot.ai.mcpgateway.logging.LogContent;
import com.fasterxml.jackson.annotation.JsonProperty;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.web.bind.annotation.*;
import org.springframework.http.ResponseEntity;
import reactor.core.publisher.Mono;
import kubemoot.ai.mcpgateway.authz.Caller;
import kubemoot.ai.mcpgateway.authz.Refusal;
import kubemoot.ai.mcpgateway.authz.ToolCallAuthorizer;
import kubemoot.ai.mcpgateway.model.CallerIdentity;
import kubemoot.ai.mcpgateway.model.McpMessage;
import kubemoot.ai.mcpgateway.model.ToolInfo;
import kubemoot.ai.mcpgateway.service.McpClientManager;
import kubemoot.ai.mcpgateway.service.MetaToolsService;
import kubemoot.ai.mcpgateway.service.ToolResolution;

import java.time.Duration;
import java.util.ArrayList;
import java.util.List;
import java.util.Map;

/**
 * REST API for tool operations.
 * Provides a simple HTTP interface for agents to call MCP tools
 * without needing full MCP protocol support (SSE/streamable-http).
 */
@RestController
@RequestMapping("/tools")
public class ToolController {

    private static final Logger log = LoggerFactory.getLogger(ToolController.class);

    private final McpClientManager clientManager;
    private final MetaToolsService metaToolsService;
    private final ToolCallAuthorizer authorizer;

    @org.springframework.beans.factory.annotation.Autowired
    public ToolController(
            McpClientManager clientManager,
            @org.springframework.beans.factory.annotation.Autowired(required = false) MetaToolsService metaToolsService,
            ToolCallAuthorizer authorizer) {
        this.clientManager = clientManager;
        this.metaToolsService = metaToolsService;
        this.authorizer = authorizer;
    }


    /**
     * The tools the caller may call, from all connected MCP servers. The caller is identified from
     * its ServiceAccount token, and a listing reveals only what its crew's policy would let it call.
     */
    @GetMapping
    public Mono<ResponseEntity<Object>> listToolsAuthorized(
            @RequestHeader(value = "Authorization", required = false) String authorization) {
        return listed(authorization, () -> Mono.just(listTools()));
    }

    /**
     * Lists the tools of every connected server, whoever asks: the routing alone, which the HTTP
     * route reaches only through {@link #listToolsAuthorized}.
     */
    public ToolListResponse listTools() {
        List<ToolInfo> tools = new ArrayList<>(clientManager.getAllTools());

        // Add meta-tools if enabled
        if (metaToolsService != null) {
            tools.addAll(metaToolsService.getMetaTools());
        }

        return new ToolListResponse(tools.size(), tools);
    }

    /**
     * The tools one person may use. The body names the conversation and the principal the
     * agent runtime holds for the turn; the gateway does not trust the pair, it uses it to ask
     * the credential broker for that person's token, and the broker answers only for the
     * conversation's real owner. Tools of a server whose calls carry the person's credential are
     * those that server offers that token; a pair the broker does not vouch for gets none of them.
     * A body without both ids is refused: the shared list is {@code GET /tools}, not a fallback here.
     */
    @PostMapping("/for-caller")
    public Mono<ResponseEntity<Object>> listToolsForCallerAuthorized(
            @RequestBody Map<String, Object> body,
            @RequestHeader(value = "Authorization", required = false) String authorization) {
        return listed(authorization, () -> listToolsForCaller(body));
    }

    /** The person's tool list, whoever asks: the routing alone, which the HTTP route reaches only through the authorized method. */
    public Mono<ToolListResponse> listToolsForCaller(Map<String, Object> body) {
        CallerIdentity who = CallerIdentity.from(body);
        if (who == null) {
            return Mono.error(new org.springframework.web.server.ResponseStatusException(
                org.springframework.http.HttpStatus.BAD_REQUEST, "conversationId and principalId are required"));
        }
        return clientManager.getToolsFor(who).map(tools -> {
            log.info("Listed {} tools for a caller", tools.size());
            return new ToolListResponse(tools.size(), tools);
        });
    }

    /**
     * The tool port's call route. The caller is identified from its ServiceAccount token and the
     * call is allowed only when the crew's policy allows that tool; a refusal is a plain
     * {@code {"isError":true,"content":"refused: ..."}} with 401, 403 or 503 and the call goes no
     * further. Meta-tools only search and load tool definitions, so any registered agent may use them.
     */
    @PostMapping("/{toolName}/call")
    public Mono<ResponseEntity<ToolCallResponse>> callToolAuthorized(
            @PathVariable String toolName,
            @RequestBody ToolCallRequest request,
            @RequestHeader(value = "Authorization", required = false) String authorization) {
        if (authorizer == null) {
            return Mono.just(refused(new Refusal(503, "refused: this gateway has no call authorizer")));
        }
        return authorizer.identifyAsync(authorization)
            .flatMap(caller -> authorizeAndCall(caller, toolName, request))
            .onErrorResume(Refusal.class, refusal -> {
                log.warn("Tool call refused ({}): {}", refusal.status(), refusal.getMessage());
                return Mono.just(refused(refusal));
            });
    }

    private Mono<ResponseEntity<ToolCallResponse>> authorizeAndCall(Caller caller, String toolName, ToolCallRequest request) {
        if (metaToolsService == null || !metaToolsService.isMetaTool(toolName)) {
            ToolResolution resolution = clientManager.resolveTool(request.server(), toolName);
            if (resolution.isFound()) {
                Map<String, Object> arguments = request.arguments() != null ? request.arguments() : Map.of();
                try {
                    authorizer.authorize(caller, resolution.offeredBy().get(0), resolution.toolName(), arguments.keySet());
                } catch (Refusal refusal) {
                    return Mono.error(refusal);
                }
            }
        }
        return callTool(toolName, request).map(ResponseEntity::ok);
    }

    /** Identifies the caller, lists, and keeps only the tools the caller may call (and the meta-tools). */
    private Mono<ResponseEntity<Object>> listed(String authorization, java.util.function.Supplier<Mono<ToolListResponse>> list) {
        if (authorizer == null) {
            return Mono.just(refusedList(new Refusal(503, "refused: this gateway has no call authorizer")));
        }
        return authorizer.identifyAsync(authorization)
            .flatMap(caller -> list.get().map(all -> {
                List<ToolInfo> tools = authorizer.visible(caller, all.tools(), metaToolNames());
                return ResponseEntity.ok((Object) new ToolListResponse(tools.size(), tools));
            }))
            .onErrorResume(Refusal.class, refusal -> {
                log.warn("Tool list refused ({}): {}", refusal.status(), refusal.getMessage());
                return Mono.just(refusedList(refusal));
            });
    }

    private java.util.Set<String> metaToolNames() {
        return metaToolsService == null ? java.util.Set.of()
            : metaToolsService.getMetaTools().stream().map(ToolInfo::name).collect(java.util.stream.Collectors.toSet());
    }

    private static ResponseEntity<Object> refusedList(Refusal refusal) {
        return ResponseEntity.status(refusal.status()).body(new ToolCallResponse(true, refusal.getMessage()));
    }

    private static ResponseEntity<ToolCallResponse> refused(Refusal refusal) {
        return ResponseEntity.status(refusal.status()).body(new ToolCallResponse(true, refusal.getMessage()));
    }

    /**
     * Call a tool by name with the provided arguments, once the caller is authorized.
     * Routes the call to the backend MCP server the request names, or to the one server that offers
     * the tool; a name several servers offer is refused rather than routed to one of them.
     *
     * @param toolName The name of the tool to call
     * @param request The request containing tool arguments
     * @return The tool call result
     */
    public Mono<ToolCallResponse> callTool(
            @PathVariable String toolName,
            @RequestBody ToolCallRequest request) {

        Map<String, Object> arguments = request.arguments() != null ? request.arguments() : Map.of();
        log.info("Tool call request: {}", toolName);

        // Check if it's a meta-tool
        if (metaToolsService != null && metaToolsService.isMetaTool(toolName)) {
            return callMetaTool(toolName, arguments);
        }

        // The call goes to the server it names, or to the one server that offers the tool; never to a guess
        ToolResolution resolution = clientManager.resolveTool(request.server(), toolName);
        if (!resolution.isFound()) {
            log.warn("Tool call not routed: {}", resolution.failure());
            return Mono.just(new ToolCallResponse(true, resolution.failure()));
        }

        return forwardToolCall(resolution.serverId(), resolution.offeredBy().get(0), toolName, arguments, request.meta());
    }

    /**
     * Execute a meta-tool and wrap the result (or failure) in a ToolCallResponse.
     */
    private Mono<ToolCallResponse> callMetaTool(String toolName, Map<String, Object> arguments) {
        log.info("Executing meta-tool: {}", toolName);
        try {
            String result = metaToolsService.executeMetaTool(toolName, arguments);
            return Mono.just(new ToolCallResponse(false, result));
        } catch (Exception e) {
            log.error("Meta-tool execution failed: {}", LogContent.reason(e));
            return Mono.just(new ToolCallResponse(true, "Meta-tool error: " + e.getMessage()));
        }
    }

    /**
     * Build an MCP request, forward it to the backend server, and map the
     * response (or error) into a ToolCallResponse.
     */
    private Mono<ToolCallResponse> forwardToolCall(String serverId, String serverName, String toolName,
                                                   Map<String, Object> arguments, Map<String, Object> meta) {
        McpMessage mcpRequest = McpMessage.toolsCall(System.currentTimeMillis(), toolName, arguments, meta);
        long started = System.nanoTime();

        // The ids come from _meta only; toolsCall drops them from what is forwarded.
        return clientManager.forwardRequest(serverId, mcpRequest, CallerIdentity.from(meta))
            .map(ToolController::toToolCallResponse)
            .onErrorResume(e -> {
                log.error("Tool call failed: {}", LogContent.reason(e));
                return Mono.just(new ToolCallResponse(true, "Error: " + e.getMessage()));
            })
            .doOnNext(response -> log.info(outcomeLine(serverName, toolName, response,
                Duration.ofNanos(System.nanoTime() - started))));
    }

    private static final int OUTCOME_REASON_CHARS = 160;

    /**
     * The one line that says how a routed call ended: the server it went to, ok or error, how
     * long it took and, for an error, the first line of its reason. A successful result is never
     * quoted, arguments are never written, and a credential in the reason is cut at the first
     * "Bearer" so none reaches a log. Package-private for unit testing.
     */
    static String outcomeLine(String serverName, String toolName, ToolCallResponse response, Duration took) {
        String line = "Tool call outcome: " + toolName + " server=" + serverName
            + " result=" + (response.isError() ? "error" : "ok") + " ms=" + took.toMillis();
        if (!response.isError()) {
            return line;
        }
        return line + " reason=\"" + firstLine(response.content()) + "\"";
    }

    private static String firstLine(String text) {
        String first = text == null ? "" : text.strip().lines().findFirst().orElse("").strip();
        int bearer = first.toLowerCase(java.util.Locale.ROOT).indexOf("bearer");
        if (bearer >= 0) {
            first = first.substring(0, bearer) + "<redacted>";
        }
        first = first.replace("\"", "'");
        return first.length() > OUTCOME_REASON_CHARS ? first.substring(0, OUTCOME_REASON_CHARS) : first;
    }

    /**
     * Map a backend MCP response into a ToolCallResponse, surfacing any error.
     */
    static ToolCallResponse toToolCallResponse(McpMessage response) {
        if (response.error() != null) {
            return new ToolCallResponse(true, response.error().message());
        }

        // Extract content from MCP response; the upstream isError flag passes through
        String content = extractContent(response.result());
        return new ToolCallResponse(upstreamIsError(response.result()), content);
    }

    /** True only when the upstream result carries {@code isError: true}. */
    private static boolean upstreamIsError(Object result) {
        return result instanceof Map<?, ?> resultMap && Boolean.TRUE.equals(resultMap.get("isError"));
    }

    /**
     * Extract text content from MCP result.
     * MCP tools return content as: { "content": [{ "type": "text", "text": "..." }] }
     */
    static String extractContent(Object result) {
        if (result == null) {
            return "";
        }

        if (result instanceof Map<?, ?> resultMap
                && resultMap.get("content") instanceof List<?> contentList) {
            return joinContentText(contentList);
        }

        return result.toString();
    }

    /**
     * Join the "text" fields of MCP content items, separated by newlines.
     * Non-map items and items without a "text" field are skipped.
     */
    private static String joinContentText(List<?> contentList) {
        StringBuilder sb = new StringBuilder();
        for (Object item : contentList) {
            appendItemText(sb, item);
        }
        return sb.toString();
    }

    private static void appendItemText(StringBuilder sb, Object item) {
        if (item instanceof Map<?, ?> contentItem) {
            Object text = contentItem.get("text");
            if (text != null) {
                if (sb.length() > 0) {
                    sb.append("\n");
                }
                sb.append(text);
            }
        }
    }

    // Request/Response DTOs
    /** {@code server} is the registered name of the MCPServer the call is for; absent, the tool must have one owner. */
    public record ToolCallRequest(Map<String, Object> arguments,
                                  @JsonProperty("_meta") Map<String, Object> meta,
                                  String server) {
        public ToolCallRequest(Map<String, Object> arguments, Map<String, Object> meta) {
            this(arguments, meta, null);
        }

        public ToolCallRequest(Map<String, Object> arguments) {
            this(arguments, null, null);
        }
    }
    public record ToolCallResponse(boolean isError, String content) {}
    public record ToolListResponse(int count, List<ToolInfo> tools) {}
}
