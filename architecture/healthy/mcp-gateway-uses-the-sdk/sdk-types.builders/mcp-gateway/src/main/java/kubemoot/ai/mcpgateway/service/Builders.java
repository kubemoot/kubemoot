package kubemoot.ai.mcpgateway.service;

import io.modelcontextprotocol.client.McpAsyncClient;
import io.modelcontextprotocol.client.McpClient;
import io.modelcontextprotocol.server.McpAsyncServer;
import io.modelcontextprotocol.server.McpServer;
import io.modelcontextprotocol.spec.McpClientTransport;
import io.modelcontextprotocol.spec.McpServerTransportProvider;

/** Builds an SDK client and an SDK server. */
class Builders {

    McpAsyncClient client(McpClientTransport transport) {
        return McpClient.async(transport).build();
    }

    McpAsyncServer server(McpServerTransportProvider provider) {
        return McpServer.async(provider).build();
    }
}
