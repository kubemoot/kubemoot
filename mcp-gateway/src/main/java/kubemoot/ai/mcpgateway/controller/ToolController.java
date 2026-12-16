package kubemoot.ai.mcpgateway.controller;

import kubemoot.ai.mcpgateway.logging.LogContent;
import com.fasterxml.jackson.annotation.JsonProperty;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.http.HttpHeaders;
import org.springframework.http.HttpStatus;
import org.springframework.web.server.ResponseStatusException;
import org.springframework.web.bind.annotation.*;
import reactor.core.publisher.Mono;
import kubemoot.ai.mcpgateway.model.CallerIdentity;
import kubemoot.ai.mcpgateway.model.CallerToken;
import io.modelcontextprotocol.spec.McpSchema;
import kubemoot.ai.mcpgateway.model.ToolCall;
import kubemoot.ai.mcpgateway.model.ToolReply;
import kubemoot.ai.mcpgateway.model.ToolInfo;
import kubemoot.ai.mcpgateway.service.CallerScope;
import kubemoot.ai.mcpgateway.service.CallerScopes;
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
    private final CallerScopes callerScopes;

    public ToolController(
            McpClientManager clientManager,
            @org.springframework.beans.factory.annotation.Autowired(required = false) MetaToolsService metaToolsService) {
        this(clientManager, metaToolsService, CallerScopes.unscoped());
    }

    @org.springframework.beans.factory.annotation.Autowired
    public ToolController(McpClientManager clientManager,
            @org.springframework.beans.factory.annotation.Autowired(required = false) MetaToolsService metaToolsService,
            CallerScopes callerScopes) {
        this.clientManager = clientManager;
        this.metaToolsService = metaToolsService;
        this.callerScopes = callerScopes;
    }

    /**
     * List all available tools from all connected MCP servers.
     */
    @GetMapping
    public ToolListResponse listTools(@RequestHeader HttpHeaders headers) {
        CallerScopes.Caller caller = callerScopes.admit(headers).orElseThrow(ToolController::noCaller);
        List<ToolInfo> tools = new ArrayList<>(clientManager.getAllTools().stream()
            .filter(t -> caller.scope().allows(t.serverName(), t.name())).toList());

        // Add meta-tools if enabled
        if (metaToolsService != null) {
            tools.addAll(metaToolsService.getMetaTools());
        }

        return new ToolListResponse(tools.size(), tools);
    }

    /** As {@link #listTools(HttpHeaders)}, for a request that names no caller. */
    public ToolListResponse listTools() {
        return listTools(new HttpHeaders());
    }

    /** The refusal for a request on a scoped gateway that names no caller and is not the operator's. */
    private static ResponseStatusException noCaller() {
        return new ResponseStatusException(HttpStatus.UNAUTHORIZED, "the request names no caller");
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
    public Mono<ToolListResponse> listToolsForCaller(@RequestBody Map<String, Object> body,
                                                     @RequestHeader HttpHeaders headers) {
        CallerIdentity who = CallerIdentity.from(body);
        if (who == null) {
            return Mono.error(new ResponseStatusException(
                HttpStatus.BAD_REQUEST, "conversationId and principalId are required"));
        }
        // Behind a tool gateway, the list names only what the verified caller may use.
        var caller = callerScopes.admit(headers);
        if (caller.isEmpty()) {
            return Mono.error(noCaller());
        }
        CallerScope scope = caller.get().scope();
        return clientManager.getToolsFor(who).map(all -> {
            List<ToolInfo> tools = all.stream().filter(t -> scope.allows(t.serverName(), t.name())).toList();
            log.info("Listed {} tools for a caller", tools.size());
            return new ToolListResponse(tools.size(), tools);
        });
    }

    /** As {@link #listToolsForCaller(Map, HttpHeaders)}, for a request that names no caller. */
    public Mono<ToolListResponse> listToolsForCaller(Map<String, Object> body) {
        return listToolsForCaller(body, new HttpHeaders());
    }

    /**
     * Call a tool by name with the provided arguments.
     * Routes the call to the backend MCP server the request names, or to the one server that offers
     * the tool; a name several servers offer is refused rather than routed to one of them.
     *
     * @param toolName The name of the tool to call
     * @param request The request containing tool arguments
     * @return The tool call result
     */
    @PostMapping("/{toolName}/call")
    public Mono<ToolCallResponse> callTool(
            @PathVariable String toolName,
            @RequestBody ToolCallRequest request,
            @RequestHeader HttpHeaders headers) {

        var caller = callerScopes.admit(headers);
        if (caller.isEmpty()) {
            return Mono.error(noCaller());
        }
        Map<String, Object> arguments = request.arguments() != null ? request.arguments() : Map.of();
        log.info("Tool call request: {}", toolName);

        // Check if it's a meta-tool
        if (metaToolsService != null && metaToolsService.isMetaTool(toolName)) {
            return callMetaTool(toolName, arguments, caller.get().scope());
        }

        // The call goes to the server it names, or to the one server that offers the tool; never to a guess
        ToolResolution resolution = clientManager.resolveTool(request.server(), toolName);
        if (!resolution.isFound()) {
            log.warn("Tool call not routed: {}", resolution.failure());
            return Mono.just(new ToolCallResponse(true, resolution.failure()));
        }

        return forwardToolCall(resolution.serverId(), resolution.offeredBy().get(0), toolName, arguments, request.meta(),
            crewTokenOf(headers));
    }

    /** Header on which a crew's agent presents its projected ServiceAccount token, for a server that takes one. */
    static final String CREW_TOKEN_HEADER = "X-Kubemoot-Crew-Token";

    /** The crew's token the call presented, or null when it carried none or one that is not a single word. */
    private static CallerToken crewTokenOf(HttpHeaders headers) {
        String value = headers.getFirst(CREW_TOKEN_HEADER);
        if (value == null || value.isBlank()) {
            return null;
        }
        try {
            return new CallerToken(value.strip(), null);
        } catch (IllegalArgumentException e) {
            return null;
        }
    }

    /** As {@link #callTool(String, ToolCallRequest, HttpHeaders)}, for a call that names no caller. */
    public Mono<ToolCallResponse> callTool(String toolName, ToolCallRequest request) {
        return callTool(toolName, request, new HttpHeaders());
    }

    /**
     * Execute a meta-tool and wrap the result (or failure) in a ToolCallResponse.
     */
    private Mono<ToolCallResponse> callMetaTool(String toolName, Map<String, Object> arguments, CallerScope scope) {
        log.info("Executing meta-tool: {}", toolName);
        try {
            String result = metaToolsService.executeMetaTool(toolName, arguments, scope);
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
                                                   Map<String, Object> arguments, Map<String, Object> meta,
                                                   CallerToken crewToken) {
        ToolCall call = ToolCall.of(toolName, arguments, meta);
        long started = System.nanoTime();

        // The ids come from _meta only; the call drops them from what is forwarded.
        return clientManager.callTool(serverId, call, CallerIdentity.from(meta), crewToken)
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
    static ToolCallResponse toToolCallResponse(ToolReply reply) {
        if (reply.isFailure()) {
            return new ToolCallResponse(true, reply.error().message());
        }
        // The upstream isError flag passes through
        McpSchema.CallToolResult result = reply.result();
        return new ToolCallResponse(Boolean.TRUE.equals(result.isError()), extractContent(result));
    }

    /**
     * The text of a tool result: its text content parts joined by newlines, or, for a result that
     * carries only structured content, that content as text.
     */
    static String extractContent(McpSchema.CallToolResult result) {
        if (result == null) {
            return "";
        }
        if (result.content() != null && !result.content().isEmpty()) {
            return result.content().stream()
                .filter(McpSchema.TextContent.class::isInstance)
                .map(part -> ((McpSchema.TextContent) part).text())
                .filter(java.util.Objects::nonNull)
                .collect(java.util.stream.Collectors.joining("\n"));
        }
        return result.structuredContent() == null ? "" : result.structuredContent().toString();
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
