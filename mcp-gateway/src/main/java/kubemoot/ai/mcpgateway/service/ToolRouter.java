package kubemoot.ai.mcpgateway.service;

import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.stereotype.Service;
import reactor.core.publisher.Mono;
import kubemoot.ai.mcpgateway.model.CallerIdentity;
import kubemoot.ai.mcpgateway.model.CallerToken;
import io.modelcontextprotocol.spec.McpError;
import io.modelcontextprotocol.spec.McpSchema;
import kubemoot.ai.mcpgateway.model.ToolCall;
import kubemoot.ai.mcpgateway.model.ToolReply;
import kubemoot.ai.mcpgateway.model.ToolInfo;

import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;

@Service
public class ToolRouter {

    private static final Logger log = LoggerFactory.getLogger(ToolRouter.class);

    private static final int JSON_RPC_INVALID_PARAMS = -32602;
    /** The keys of a listed tool's {@code _meta}: its server, its name at that server, and whether the server lists per person. */
    public static final String META_SERVER = "kubemoot.ai/server";
    public static final String META_TOOL = "kubemoot.ai/tool";
    public static final String META_PER_PERSON = "kubemoot.ai/perPerson";
    /** Set on a tool of a server that reads or writes the crew's workspace: its calls name their folder. */
    public static final String META_WORKSPACE = "kubemoot.ai/workspace";

    private final McpClientManager clientManager;
    private final MetaToolsService metaToolsService;

    public ToolRouter(
            McpClientManager clientManager,
            @Autowired(required = false) MetaToolsService metaToolsService) {
        this.clientManager = clientManager;
        this.metaToolsService = metaToolsService;
    }

    /**
     * The tools this endpoint offers, with the names a client sees (see {@link ToolNames}) and,
     * for a tool of a server, the server and the tool's name there in {@code _meta}, so a client that
     * reads only this list (the tool gateway's clients do) can scope its tools by server as the REST
     * list lets it. The meta-tools follow when enabled.
     */
    public List<McpSchema.Tool> listTools() {
        List<ToolInfo> own = clientManager.getAllTools();
        List<ToolInfo> exposed = ToolNames.exposed(own);
        List<McpSchema.Tool> tools = new ArrayList<>(exposed.size());
        for (int i = 0; i < exposed.size(); i++) {
            tools.add(listed(exposed.get(i), own.get(i)));
        }
        if (metaToolsService != null) {
            metaToolsService.getMetaTools().forEach(tool -> tools.add(listed(tool, null)));
        }
        return tools;
    }

    private static McpSchema.Tool listed(ToolInfo tool, ToolInfo own) {
        var builder = McpSchema.Tool.builder()
            .name(tool.name())
            .description(tool.description() != null ? tool.description() : "")
            .inputSchema(tool.inputSchema() != null ? tool.inputSchema() : Map.of());
        if (tool.annotations() != null) {
            builder.annotations(annotationsOf(tool.annotations()));
        }
        if (own != null) {
            var meta = new LinkedHashMap<String, Object>();
            meta.put(META_SERVER, own.serverName());
            meta.put(META_TOOL, own.name());
            if (own.perPerson()) {
                meta.put(META_PER_PERSON, true);
            }
            if (own.workspace()) {
                meta.put(META_WORKSPACE, true);
            }
            builder.meta(meta);
        }
        return builder.build();
    }

    private static McpSchema.ToolAnnotations annotationsOf(Map<String, Object> annotations) {
        return new McpSchema.ToolAnnotations((String) annotations.get("title"),
            (Boolean) annotations.get("readOnlyHint"), (Boolean) annotations.get("destructiveHint"),
            (Boolean) annotations.get("idempotentHint"), (Boolean) annotations.get("openWorldHint"),
            (Boolean) annotations.get("returnDirect"));
    }

    /**
     * Routes a tool call: a meta-tool is answered here, within the caller's scope; any other goes to
     * the one server the tool came from, under the name that server knows it by. A tool that is not
     * found, or that several servers offer, is an invalid-params error that says what to change. A
     * call {@link ToolCallRules} refuses is a tool error that says why, and reaches no server.
     */
    public Mono<McpSchema.CallToolResult> callTool(McpSchema.CallToolRequest request, Caller caller) {
        return route(request, caller, null);
    }

    /**
     * As {@link #callTool(McpSchema.CallToolRequest, Caller)}, for a call by a crew's agent that presented its
     * projected token for calls between crews: a server registered to take it is called with it.
     */
    public Mono<McpSchema.CallToolResult> callTool(McpSchema.CallToolRequest request, Caller caller,
                                                   CallerToken crewToken) {
        return route(request, caller, crewToken);
    }

    private Mono<McpSchema.CallToolResult> route(McpSchema.CallToolRequest request, Caller caller,
                                                 CallerToken crewToken) {
        String toolName = request.name();
        Map<String, Object> arguments = request.arguments() == null ? Map.of() : request.arguments();

        log.info("Routing tool call: {}", toolName);

        if (metaToolsService != null && metaToolsService.isMetaTool(toolName)) {
            var notTheirs = ToolCallRules.metaRefusal(caller, toolName);
            if (notTheirs.isPresent()) {
                return refused(notTheirs.get());
            }
            log.info("Executing meta-tool: {}", toolName);
            String result = metaToolsService.executeMetaTool(toolName, arguments, caller.scope());
            return Mono.just(McpSchema.CallToolResult.builder().addTextContent(result).build());
        }

        ToolResolution resolution = resolve(toolName);
        if (!resolution.isFound()) {
            return Mono.error(McpError.builder(JSON_RPC_INVALID_PARAMS).message(resolution.failure()).build());
        }

        var refusal = ToolCallRules.refusal(caller, resolution.offeredBy().get(0), resolution.toolName(),
            clientManager.usesWorkspace(resolution.serverId()), request.meta());
        if (refusal.isPresent()) {
            return refused(refusal.get());
        }

        ToolCall forward = ToolCall.of(resolution.toolName(), arguments, request.meta());
        CallerIdentity who = CallerIdentity.from(request.meta());
        Mono<ToolReply> reply = crewToken == null ? clientManager.callTool(resolution.serverId(), forward, who)
            : clientManager.callTool(resolution.serverId(), forward, who, crewToken);
        return reply.flatMap(ToolRouter::result);
    }

    private static Mono<McpSchema.CallToolResult> refused(String why) {
        log.warn("Tool call refused: {}", why);
        return Mono.just(McpSchema.CallToolResult.builder().addTextContent(why).isError(true).build());
    }

    /** The reply as the SDK server answers it: the result, or the MCP error the backend gave. */
    private static Mono<McpSchema.CallToolResult> result(ToolReply reply) {
        if (reply.isFailure()) {
            return Mono.error(McpError.builder(reply.error().code()).message(reply.error().message()).build());
        }
        return Mono.just(reply.result());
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
}
