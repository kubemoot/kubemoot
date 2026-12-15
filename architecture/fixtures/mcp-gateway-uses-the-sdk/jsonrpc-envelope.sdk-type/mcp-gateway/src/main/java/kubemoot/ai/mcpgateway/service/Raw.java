package kubemoot.ai.mcpgateway.service;

import io.modelcontextprotocol.spec.McpSchema;

/** Builds a request envelope with the SDK's type. */
class Raw {

    McpSchema.JSONRPCRequest request(Object id) {
        return new McpSchema.JSONRPCRequest(McpSchema.JSONRPC_VERSION, "ping", id, null);
    }
}
