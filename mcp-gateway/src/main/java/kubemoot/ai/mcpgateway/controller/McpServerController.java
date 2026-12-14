package kubemoot.ai.mcpgateway.controller;

import kubemoot.ai.mcpgateway.logging.LogContent;
import com.fasterxml.jackson.core.JsonProcessingException;
import com.fasterxml.jackson.databind.ObjectMapper;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.http.HttpHeaders;
import org.springframework.http.HttpStatus;
import org.springframework.web.server.ResponseStatusException;
import org.springframework.http.MediaType;
import org.springframework.http.codec.ServerSentEvent;
import org.springframework.web.bind.annotation.*;
import reactor.core.publisher.Flux;
import reactor.core.publisher.Mono;
import reactor.core.publisher.Sinks;
import kubemoot.ai.mcpgateway.model.McpMessage;
import kubemoot.ai.mcpgateway.service.CallerScopes;
import kubemoot.ai.mcpgateway.service.ToolRouter;

import java.time.Duration;
import java.util.Map;
import java.util.UUID;
import java.util.concurrent.ConcurrentHashMap;

@RestController
@RequestMapping("/mcp")
public class McpServerController {

    private static final Logger log = LoggerFactory.getLogger(McpServerController.class);
    private static final String MESSAGES_PATH = "/mcp/messages";

    private final ToolRouter toolRouter;
    private final ObjectMapper objectMapper;
    private final Map<String, Sinks.Many<ServerSentEvent<String>>> clientSinks = new ConcurrentHashMap<>();

    /** The caller each SSE session was opened by: a message for the session must come from the same one. */
    private final Map<String, String> sessionSubjects = new ConcurrentHashMap<>();

    private final CallerScopes callerScopes;

    public McpServerController(ToolRouter toolRouter, ObjectMapper objectMapper) {
        this(toolRouter, objectMapper, CallerScopes.unscoped());
    }

    @Autowired
    public McpServerController(ToolRouter toolRouter, ObjectMapper objectMapper, CallerScopes callerScopes) {
        this.toolRouter = toolRouter;
        this.objectMapper = objectMapper;
        this.callerScopes = callerScopes;
    }

    /** As {@link #connectSse(HttpHeaders)}, for a client that names no caller. */
    public Flux<ServerSentEvent<String>> connectSse() {
        return connectSse(new HttpHeaders());
    }

    @GetMapping(produces = MediaType.TEXT_EVENT_STREAM_VALUE)
    public Flux<ServerSentEvent<String>> connectSse(@RequestHeader HttpHeaders headers) {
        var caller = callerScopes.admit(headers);
        if (caller.isEmpty()) {
            return Flux.error(noCaller());
        }
        String clientId = UUID.randomUUID().toString();
        log.info("New SSE client connected: {}", clientId);
        sessionSubjects.put(clientId, caller.get().subject());

        Sinks.Many<ServerSentEvent<String>> sink = Sinks.many().multicast().onBackpressureBuffer();
        clientSinks.put(clientId, sink);

        // The MCP SSE transport's endpoint event carries the URI itself as its data, not a JSON object.
        sink.tryEmitNext(ServerSentEvent.<String>builder()
            .event("endpoint")
            .data(MESSAGES_PATH + "?sessionId=" + clientId)
            .build());

        return sink.asFlux()
            .mergeWith(keepAlive())
            .doOnCancel(() -> {
                log.info("SSE client disconnected: {}", clientId);
                clientSinks.remove(clientId);
                sessionSubjects.remove(clientId);
            })
            .doOnTerminate(() -> {
                log.info("SSE stream terminated for client: {}", clientId);
                clientSinks.remove(clientId);
                sessionSubjects.remove(clientId);
            });
    }

    /** As {@link #handleMessage(String, HttpHeaders, McpMessage)}, for a message that names no caller. */
    public Mono<McpMessage> handleMessage(String sessionId, McpMessage request) {
        return handleMessage(sessionId, new HttpHeaders(), request);
    }

    @PostMapping(value = "/messages", consumes = MediaType.APPLICATION_JSON_VALUE, produces = MediaType.APPLICATION_JSON_VALUE)
    public Mono<McpMessage> handleMessage(
            @RequestParam(value = "sessionId", required = false) String sessionId,
            @RequestHeader HttpHeaders headers,
            @RequestBody McpMessage request) {

        log.debug("Received MCP message: method={}, id={}", request.method(), request.id());

        // The caller header is read only when one is configured; the operator configures it together
        // with the network rule that makes the tool gateway this port's only client.
        var caller = callerScopes.admit(headers);
        if (caller.isEmpty()) {
            return Mono.error(noCaller());
        }
        String opener = sessionId == null ? null : sessionSubjects.get(sessionId);
        if (opener != null && !opener.equals(caller.get().subject())) {
            return Mono.error(new ResponseStatusException(HttpStatus.FORBIDDEN,
                "the session was opened by another caller"));
        }
        return toolRouter.handleRequest(request, caller.get().scope())
            .doOnNext(response -> {
                // If there's an active SSE session, also send the response via SSE
                if (sessionId != null && clientSinks.containsKey(sessionId)) {
                    try {
                        String jsonResponse = objectMapper.writeValueAsString(response);
                        clientSinks.get(sessionId).tryEmitNext(
                            ServerSentEvent.<String>builder()
                                .event("message")
                                .data(jsonResponse)
                                .build()
                        );
                    } catch (JsonProcessingException e) {
                        log.error("Failed to serialize response for SSE: {}", LogContent.reason(e));
                    }
                }
            });
    }

    private static ResponseStatusException noCaller() {
        return new ResponseStatusException(HttpStatus.UNAUTHORIZED, "the request names no caller");
    }

    private Flux<ServerSentEvent<String>> keepAlive() {
        return Flux.interval(Duration.ofSeconds(30))
            .map(i -> ServerSentEvent.<String>builder()
                .comment("keepalive")
                .build());
    }
}
