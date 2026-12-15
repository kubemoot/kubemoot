package kubemoot.ai.mcpgateway.service;

import io.modelcontextprotocol.spec.McpServerSession;
import io.modelcontextprotocol.spec.McpServerTransportProvider;
import reactor.core.publisher.Mono;

/** Wraps the SDK's provider to note each session it opens. */
abstract class Binding implements McpServerTransportProvider {

    @Override
    public void setSessionFactory(McpServerSession.Factory factory) {
    }

    @Override
    public Mono<Void> closeGracefully() {
        return Mono.empty();
    }
}
