package kubemoot.ai.mcpgateway.mcpserver;

import io.modelcontextprotocol.server.McpAsyncServer;
import io.modelcontextprotocol.server.McpServerFeatures;
import io.modelcontextprotocol.spec.McpSchema;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import reactor.core.publisher.Mono;

import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.function.BiFunction;
import java.util.function.Supplier;

/**
 * Keeps the tools the SDK server offers equal to the tools the gateway holds. The SDK server lists
 * the specifications registered with it, and the gateway's tools change whenever a backend server
 * connects, is re-listed or is removed, so after each change the registered set is brought to the
 * current one: a tool that is gone is removed, a new or changed one is added. Every registered
 * tool is answered by the one handler, which routes the call by the tool's name.
 */
final class ToolListSync {

    private static final Logger log = LoggerFactory.getLogger(ToolListSync.class);

    private final McpAsyncServer server;
    private final Supplier<List<McpSchema.Tool>> current;
    private final BiFunction<io.modelcontextprotocol.server.McpAsyncServerExchange, McpSchema.CallToolRequest,
        Mono<McpSchema.CallToolResult>> handler;
    private final Map<String, McpSchema.Tool> registered = new LinkedHashMap<>();

    ToolListSync(McpAsyncServer server, Supplier<List<McpSchema.Tool>> current,
                 BiFunction<io.modelcontextprotocol.server.McpAsyncServerExchange, McpSchema.CallToolRequest,
                     Mono<McpSchema.CallToolResult>> handler) {
        this.server = server;
        this.current = current;
        this.handler = handler;
    }

    /** Brings the registered tools to the current ones. Calls are serialized: the registered set is one map. */
    synchronized void sync() {
        Map<String, McpSchema.Tool> wanted = new LinkedHashMap<>();
        for (McpSchema.Tool tool : current.get()) {
            wanted.put(tool.name(), tool);
        }
        removeGone(wanted);
        addNewOrChanged(wanted);
    }

    private void removeGone(Map<String, McpSchema.Tool> wanted) {
        for (String name : List.copyOf(registered.keySet())) {
            if (!wanted.containsKey(name)) {
                server.removeTool(name).onErrorResume(e -> logFailure("remove", name, e)).block();
                registered.remove(name);
            }
        }
    }

    private void addNewOrChanged(Map<String, McpSchema.Tool> wanted) {
        for (Map.Entry<String, McpSchema.Tool> entry : wanted.entrySet()) {
            McpSchema.Tool previous = registered.get(entry.getKey());
            if (entry.getValue().equals(previous)) {
                continue;
            }
            if (previous != null) {
                server.removeTool(entry.getKey()).onErrorResume(e -> logFailure("replace", entry.getKey(), e)).block();
            }
            server.addTool(new McpServerFeatures.AsyncToolSpecification(entry.getValue(), handler))
                .onErrorResume(e -> logFailure("add", entry.getKey(), e))
                .block();
            registered.put(entry.getKey(), entry.getValue());
        }
    }

    private static Mono<Void> logFailure(String what, String name, Throwable e) {
        log.warn("Could not {} tool {} on the MCP endpoint: {}", what, name, e.getMessage());
        return Mono.empty();
    }
}
