package kubemoot.ai.mcpgateway.service;

import io.modelcontextprotocol.client.McpAsyncClient;
import io.modelcontextprotocol.spec.McpSchema;
import reactor.core.publisher.Mono;

/** Calls a tool of a backend server on an open SDK session. */
public class ToolCaller {

    private final McpAsyncClient client;

    public ToolCaller(McpAsyncClient client) {
        this.client = client;
    }

    public Mono<McpSchema.CallToolResult> call(String name) {
        return client.callTool(new McpSchema.CallToolRequest(name, java.util.Map.of(), null));
    }
}
