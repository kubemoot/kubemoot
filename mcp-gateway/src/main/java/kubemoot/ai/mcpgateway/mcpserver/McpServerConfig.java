package kubemoot.ai.mcpgateway.mcpserver;

import io.modelcontextprotocol.common.McpTransportContext;
import io.modelcontextprotocol.json.McpJsonDefaults;
import io.modelcontextprotocol.json.McpJsonMapper;
import io.modelcontextprotocol.server.McpAsyncServer;
import io.modelcontextprotocol.server.McpAsyncServerExchange;
import io.modelcontextprotocol.server.McpServer;
import io.modelcontextprotocol.spec.McpSchema;
import kubemoot.ai.mcpgateway.config.McpWire;
import kubemoot.ai.mcpgateway.model.CallerToken;
import kubemoot.ai.mcpgateway.service.Caller;
import kubemoot.ai.mcpgateway.service.CallerScopes;
import kubemoot.ai.mcpgateway.service.McpClientManager;
import kubemoot.ai.mcpgateway.service.ToolRouter;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.ai.mcp.server.webmvc.transport.WebMvcSseServerTransportProvider;
import org.springframework.ai.mcp.server.webmvc.transport.WebMvcStreamableServerTransportProvider;
import org.springframework.beans.factory.annotation.Qualifier;
import org.springframework.context.SmartLifecycle;
import org.springframework.context.annotation.Bean;
import org.springframework.context.annotation.Configuration;
import org.springframework.web.servlet.function.RequestPredicates;
import org.springframework.web.servlet.function.RouterFunction;
import org.springframework.web.servlet.function.RouterFunctions;
import org.springframework.web.servlet.function.ServerRequest;
import org.springframework.web.servlet.function.ServerResponse;
import reactor.core.publisher.Mono;
import reactor.core.scheduler.Schedulers;

import java.time.Duration;
import java.util.Map;

/**
 * The gateway's own MCP endpoint, served by the official MCP Java SDK. The SDK owns the protocol:
 * the handshake, the sessions, the framing, the notifications. Two transports serve one server:
 * Streamable HTTP at {@code POST/GET/DELETE /mcp}, and SSE at {@code GET /mcp} (a request that names
 * no session) with its messages at {@code POST /mcp/messages}, for the clients that still speak it.
 * What stays Kubemoot's is wired in here: who may reach the endpoint and whose each session is
 * ({@link SessionGuard}), the tools offered ({@link ToolRouter}, kept equal to the gateway's by
 * {@link ToolListSync}) and each call's caller scope, read from the request by the context extractor.
 */
@Configuration
@SuppressWarnings("removal") // Spring AI deprecates its SSE server; SSE stays served while a client uses it
public class McpServerConfig {

    private static final Logger log = LoggerFactory.getLogger(McpServerConfig.class);

    static final String MCP_PATH = "/mcp";
    static final String MESSAGES_PATH = "/mcp/messages";
    private static final String CALLER_KEY = "kubemoot.caller";
    private static final String CREW_TOKEN_KEY = "kubemoot.crewToken";
    private static final Duration SESSIONS_END_DEADLINE = Duration.ofSeconds(5);

    @Bean
    McpJsonMapper mcpJsonMapper() {
        return McpJsonDefaults.getMapper();
    }

    @Bean
    SessionGuard sessionGuard() {
        return new SessionGuard();
    }

    @Bean
    WebMvcStreamableServerTransportProvider streamableTransport(McpJsonMapper mapper) {
        return WebMvcStreamableServerTransportProvider.builder()
            .jsonMapper(mapper)
            .mcpEndpoint(MCP_PATH)
            .contextExtractor(McpServerConfig::contextOf)
            .build();
    }

    @Bean
    WebMvcSseServerTransportProvider sseTransport(McpJsonMapper mapper) {
        return WebMvcSseServerTransportProvider.builder()
            .jsonMapper(mapper)
            .sseEndpoint(MCP_PATH)
            .messageEndpoint(MESSAGES_PATH)
            .contextExtractor(McpServerConfig::contextOf)
            .build();
    }

    /** The caller admitted for the request, as the tool handlers read it. */
    private static McpTransportContext contextOf(ServerRequest request) {
        Object caller = request.attribute(CallerScopes.CALLER_ATTRIBUTE).orElse(null);
        if (caller == null) {
            return McpTransportContext.EMPTY;
        }
        CallerToken crew = CallerToken.ofCrewHeader(request.headers().firstHeader(CallerToken.CREW_HEADER));
        return crew == null ? McpTransportContext.create(Map.of(CALLER_KEY, caller))
            : McpTransportContext.create(Map.of(CALLER_KEY, caller, CREW_TOKEN_KEY, crew));
    }

    /** The server behind Streamable HTTP; it binds each session it opens to the request's caller. */
    @Bean(name = "streamableServer", destroyMethod = "close")
    McpAsyncServer streamableServer(WebMvcStreamableServerTransportProvider streamable, SessionGuard guard) {
        return serverOn(McpServer.async(new BoundTransports.Streamable(streamable, guard)));
    }

    /** The server behind SSE; it binds each session it opens to the request's caller. */
    @Bean(name = "sseServer", destroyMethod = "close")
    McpAsyncServer sseServer(WebMvcSseServerTransportProvider sse, SessionGuard guard) {
        return serverOn(McpServer.async(new BoundTransports.Sse(sse, guard)));
    }

    /**
     * One server's identity and capabilities. Its resources and prompts are empty lists, as the gateway
     * has always answered them; its tools are kept to the gateway's by {@link ToolListSync}.
     */
    private static McpAsyncServer serverOn(McpServer.AsyncSpecification<?> specification) {
        McpAsyncServer server = specification
            .serverInfo(McpWire.GATEWAY_NAME, McpWire.version())
            .capabilities(McpSchema.ServerCapabilities.builder()
                .tools(true).resources(false, true).prompts(true).build())
            .strictToolNameValidation(false)
            .validateToolInputs(false)
            .addToolFilter((context, tool) -> Mono.just(visibleTo(callerOf(context), tool)))
            .build();
        log.info("MCP endpoint served by the MCP Java SDK at {}", MCP_PATH);
        return server;
    }

    /** Keeps both SDK servers' tools equal to the gateway's, now and after each change. */
    @Bean
    ToolListSyncs toolListSyncs(@Qualifier("streamableServer") McpAsyncServer streamable,
                                @Qualifier("sseServer") McpAsyncServer sse, ToolRouter router,
                                McpClientManager clientManager) {
        var syncs = new ToolListSyncs(
            new ToolListSync(streamable, router::listTools, (exchange, request) -> callTool(router, exchange, request)),
            new ToolListSync(sse, router::listTools, (exchange, request) -> callTool(router, exchange, request)));
        clientManager.onToolsChanged(syncs::syncSoon);
        syncs.sync();
        return syncs;
    }

    /** The syncs of the two servers, run together. */
    record ToolListSyncs(ToolListSync streamable, ToolListSync sse) {
        void sync() {
            streamable.sync();
            sse.sync();
        }

        /** Syncs off the caller's thread: a change is announced from an event-loop thread, which must not block. */
        void syncSoon() {
            Schedulers.boundedElastic().schedule(this::sync);
        }
    }

    /** The caller on a request's context; a request with none (never made through the guard) is nobody. */
    private static Caller callerOf(McpTransportContext context) {
        return context.get(CALLER_KEY) instanceof Caller caller ? caller : Caller.nobody();
    }

    /** Whether a listed tool is the caller's: a server's tool when in its scope, a meta-tool when it may use it. */
    static boolean visibleTo(Caller caller, McpSchema.Tool tool) {
        Map<String, Object> meta = tool.meta();
        if (meta == null || !meta.containsKey(ToolRouter.META_SERVER)) {
            return caller.mayUseMeta(tool.name());
        }
        return caller.scope().allows((String) meta.get(ToolRouter.META_SERVER), (String) meta.get(ToolRouter.META_TOOL));
    }

    private static Mono<McpSchema.CallToolResult> callTool(ToolRouter router, McpAsyncServerExchange exchange,
                                                            McpSchema.CallToolRequest request) {
        Caller caller = callerOf(exchange.transportContext());
        // The crew's token rides on the same request as the call, whether it came by the proxy or straight.
        return exchange.transportContext().get(CREW_TOKEN_KEY) instanceof CallerToken crew
            ? router.callTool(request, caller, crew) : router.callTool(request, caller);
    }

    /**
     * Ends every MCP session when the application begins to stop, before the web server waits for its
     * requests to finish: an open event stream is a request that never finishes by itself, so the
     * graceful shutdown would wait out its whole period for it.
     */
    @Bean
    SmartLifecycle mcpSessionsEnd(WebMvcStreamableServerTransportProvider streamable,
                                  WebMvcSseServerTransportProvider sse) {
        return new SmartLifecycle() {
            private volatile boolean running = true;

            @Override
            public void start() {
                running = true;
            }

            @Override
            public void stop() {
                running = false;
                Mono.when(streamable.closeGracefully(), sse.closeGracefully()).block(SESSIONS_END_DEADLINE);
            }

            @Override
            public boolean isRunning() {
                return running;
            }

            @Override
            public int getPhase() {
                return Integer.MAX_VALUE;
            }
        };
    }

    /** Both transports, behind the guard: SSE for a GET that names no session, Streamable HTTP for the rest. */
    @Bean
    RouterFunction<ServerResponse> mcpRoutes(WebMvcStreamableServerTransportProvider streamable,
                                             WebMvcSseServerTransportProvider sse, SessionGuard guard) {
        return RouterFunctions.route()
            .route(RequestPredicates.GET(MCP_PATH).and(request -> request.headers().firstHeader(McpWire.SESSION_HEADER) == null),
                request -> delegate(sse.getRouterFunction(), request))
            .route(RequestPredicates.POST(MESSAGES_PATH), request -> delegate(sse.getRouterFunction(), request))
            .add(streamable.getRouterFunction())
            .filter(guard.filter())
            .build();
    }

    private static ServerResponse delegate(RouterFunction<ServerResponse> routes, ServerRequest request)
            throws Exception {
        var handler = routes.route(request);
        return handler.isPresent() ? handler.get().handle(request) : ServerResponse.notFound().build();
    }
}
