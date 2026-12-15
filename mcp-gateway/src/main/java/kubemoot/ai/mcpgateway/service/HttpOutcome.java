package kubemoot.ai.mcpgateway.service;

import com.fasterxml.jackson.databind.ObjectMapper;
import io.modelcontextprotocol.client.McpAsyncClient;
import kubemoot.ai.mcpgateway.config.McpWire;
import org.springframework.core.io.buffer.DataBuffer;
import org.springframework.core.io.buffer.DataBufferLimitException;
import org.springframework.core.io.buffer.DefaultDataBufferFactory;
import org.springframework.http.MediaType;
import org.springframework.web.reactive.function.client.ClientResponse;
import org.springframework.web.reactive.function.client.ExchangeFilterFunction;
import reactor.core.publisher.Flux;
import reactor.core.publisher.Mono;
import reactor.core.publisher.Sinks;

import java.io.IOException;
import java.nio.charset.StandardCharsets;

/**
 * What the HTTP layer under an MCP client saw of one request: the status of a reply that was not a
 * success and the text of its body. The SDK's transports turn a refused request into one of their
 * own exceptions and, when the body is JSON, drop the status; the gateway decides what to do from
 * the status (a lost session, a refused or rejected sign-in), so an exchange filter notes it.
 * The refused reply's body is not passed on to the transport (it would log it). The note is kept in the Reactor context of the call, which the SDK carries down to the
 * transport, so concurrent calls on one client each see their own.
 */
final class HttpOutcome {

    /** The context key a call puts its outcome under. */
    static final Object KEY = HttpOutcome.class;

    private static final int MAX_BODY_BYTES = 8192;

    private static final ObjectMapper JSON = new ObjectMapper();

    private volatile int status;
    private volatile String body = "";
    private volatile boolean sessionHeld;
    private volatile McpAsyncClient client;
    private volatile long declaredBytes = -1;
    private final Sinks.One<Throwable> failure = Sinks.one();

    /** The status of the last reply that was not a success, or 0 when there was none. */
    int status() {
        return status;
    }

    /** The session the call was sent on: the one to drop when the call shows it failed, and no other. */
    McpAsyncClient client() {
        return client;
    }

    /** Notes the session the call is sent on. */
    void sentOn(McpAsyncClient session) {
        this.client = session;
    }

    /** True when a request of the call carried a session id, so the server held a session for it. */
    boolean sessionHeld() {
        return sessionHeld;
    }

    /** The body of that reply, cut to a bounded length; empty when there was none. */
    String body() {
        return body;
    }

    private void record(int statusCode, byte[] bytes) {
        this.body = new String(bytes, 0, Math.min(bytes.length, MAX_BODY_BYTES), StandardCharsets.UTF_8);
        this.status = statusCode;
    }

    /**
     * The filter that notes the status and body of each reply that is not a success and passes the
     * reply on whole. A success whose body is JSON is also read here, so a body that is too large
     * or is not JSON fails the call that asked for it at once: the SDK's transport reads such a body
     * after it has reported the request sent, and reports a failure only to a handler that cannot say
     * which call it was, so the call would wait for its deadline.
     *
     * @param maxBytes the largest reply the gateway accepts
     */
    static ExchangeFilterFunction recorder(int maxBytes) {
        return (request, next) -> Mono.deferContextual(context -> {
            HttpOutcome outcome = context.getOrDefault(KEY, null);
            if (outcome != null && request.headers().getFirst(McpWire.SESSION_HEADER) != null) {
                outcome.sessionHeld = true;
            }
            return next.exchange(request).flatMap(response -> noted(outcome, response, maxBytes));
        });
    }

    private static Mono<ClientResponse> noted(HttpOutcome outcome, ClientResponse response, int maxBytes) {
        if (outcome == null) {
            return Mono.just(response);
        }
        if (!response.statusCode().is2xxSuccessful()) {
            // The body is kept here, and the transport is given none: it logs a refusal's body, which an
            // upstream may fill with the caller's token, and the gateway answers from the note alone.
            return response.bodyToMono(byte[].class).defaultIfEmpty(new byte[0]).map(bytes -> {
                outcome.record(response.statusCode().value(), bytes);
                return replayed(response, new byte[0]);
            });
        }
        boolean json = response.headers().contentType().filter(MediaType.APPLICATION_JSON::isCompatibleWith).isPresent();
        if (!json) {
            return Mono.just(response);
        }
        long declared = response.headers().contentLength().orElse(-1);
        if (ResponseLimit.isOver(declared, maxBytes)) {
            outcome.declaredBytes = declared;
            outcome.fail(new DataBufferLimitException("the reply is " + declared + " bytes"));
            return response.releaseBody().thenReturn(replayed(response, new byte[0]));
        }
        return response.bodyToMono(byte[].class).defaultIfEmpty(new byte[0])
            .map(bytes -> {
                outcome.checkJson(bytes);
                return replayed(response, bytes);
            })
            .onErrorResume(e -> {
                outcome.fail(e);
                return Mono.just(replayed(response, new byte[0]));
            });
    }

    private static ClientResponse replayed(ClientResponse response, byte[] bytes) {
        Flux<DataBuffer> replay = bytes.length == 0 ? Flux.empty()
            : Flux.just(DefaultDataBufferFactory.sharedInstance.wrap(bytes));
        return response.mutate().body(replay).build();
    }

    private void checkJson(byte[] bytes) {
        if (bytes.length == 0) {
            return;
        }
        try {
            JSON.readTree(bytes);
        } catch (IOException e) {
            fail(new IllegalStateException("the reply is not valid JSON"));
        }
    }

    private void fail(Throwable error) {
        failure.tryEmitValue(error);
    }

    /** The size the server declared for a reply over the limit, or -1 when it declared none. */
    long declaredBytes() {
        return declaredBytes;
    }

    /**
     * The operation, failed at once with what the HTTP layer found wrong with a reply to it (a reply
     * over the limit, a body that is not JSON); the operation's own result or error when it found
     * nothing.
     */
    <T> Mono<T> guard(Mono<T> operation) {
        return Mono.firstWithSignal(operation, failure.asMono().flatMap(Mono::error));
    }
}
