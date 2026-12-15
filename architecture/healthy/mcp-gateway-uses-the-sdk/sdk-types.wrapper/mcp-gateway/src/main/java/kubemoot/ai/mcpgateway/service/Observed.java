package kubemoot.ai.mcpgateway.service;

import org.springframework.ai.mcp.client.webflux.transport.WebFluxSseClientTransport;

/** The SDK's transport, told when its stream ends. */
final class Observed extends WebFluxSseClientTransport {

    Observed() {
        super(null, null, "/sse");
    }
}
