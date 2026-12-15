package kubemoot.ai.mcpgateway.service;

import io.modelcontextprotocol.json.McpJsonMapper;
import org.springframework.ai.mcp.client.webflux.transport.WebFluxSseClientTransport;
import org.springframework.http.codec.ServerSentEvent;
import org.springframework.web.reactive.function.client.WebClient;
import reactor.core.publisher.Flux;

import java.util.function.Consumer;

/**
 * The SDK's SSE client transport, told when its event stream ends. The stream carries every reply
 * and the server's announcements, so an ended stream means the session is gone (the bridge or its
 * pod went away); the SDK transport itself does not say so, and the gateway must, to open a new
 * session at the next request instead of posting to an endpoint that no longer exists.
 */
@SuppressWarnings("removal") // Spring AI deprecates its SSE client; SSE stays for the bridge until it serves Streamable HTTP
final class ObservedSseTransport extends WebFluxSseClientTransport {

    private final Consumer<Throwable> ended;

    /**
     * @param ended called when the stream ends: with the failure, or with null when it closed cleanly
     */
    ObservedSseTransport(WebClient.Builder builder, McpJsonMapper jsonMapper, String sseEndpoint,
                         Consumer<Throwable> ended) {
        super(builder, jsonMapper, sseEndpoint);
        this.ended = ended;
    }

    @Override
    protected Flux<ServerSentEvent<String>> eventStream() {
        return super.eventStream()
            .doOnError(ended)
            .doOnComplete(() -> ended.accept(null));
    }
}
