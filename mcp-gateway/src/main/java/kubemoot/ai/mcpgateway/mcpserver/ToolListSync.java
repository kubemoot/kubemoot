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
            if (!wanted.containsKey(name) && succeeded(server.removeTool(name), "remove", name)) {
                registered.remove(name);
            }
        }
    }

    /**
     * A tool is recorded as registered only when the SDK call succeeded, so one that failed is tried
     * again at the next sync. A replacement that could not remove the old tool leaves it recorded as it
     * was, and one that removed it but could not add the new one records nothing.
     */
    private void addNewOrChanged(Map<String, McpSchema.Tool> wanted) {
        for (Map.Entry<String, McpSchema.Tool> entry : wanted.entrySet()) {
            String name = entry.getKey();
            McpSchema.Tool previous = registered.get(name);
            if (entry.getValue().equals(previous)) {
                continue;
            }
            if (previous != null) {
                if (!succeeded(server.removeTool(name), "replace", name)) {
                    continue;
                }
                registered.remove(name);
            }
            if (succeeded(server.addTool(new McpServerFeatures.AsyncToolSpecification(entry.getValue(), handler)),
                    "add", name)) {
                registered.put(name, entry.getValue());
            }
        }
    }

    private static boolean succeeded(Mono<Void> call, String what, String name) {
        try {
            call.block();
            return true;
        } catch (RuntimeException e) {
            log.warn("Could not {} tool {} on the MCP endpoint: {}", what, name, e.getMessage());
            return false;
        }
    }
}
