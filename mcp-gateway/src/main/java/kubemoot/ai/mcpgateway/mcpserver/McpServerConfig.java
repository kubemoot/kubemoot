package kubemoot.ai.mcpgateway.mcpserver;

import io.modelcontextprotocol.common.McpTransportContext;
import io.modelcontextprotocol.json.McpJsonDefaults;
import io.modelcontextprotocol.json.McpJsonMapper;
import io.modelcontextprotocol.server.McpAsyncServer;
import io.modelcontextprotocol.server.McpAsyncServerExchange;
import io.modelcontextprotocol.server.McpServer;
import io.modelcontextprotocol.spec.McpSchema;
import io.modelcontextprotocol.spec.McpServerSession;
import io.modelcontextprotocol.spec.McpServerTransportProvider;
import kubemoot.ai.mcpgateway.service.CallerScope;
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
import org.springframework.web.context.request.RequestContextHolder;
import org.springframework.web.context.request.ServletRequestAttributes;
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
    private static final String SESSION_HEADER = "Mcp-Session-Id";
    private static final Duration SESSIONS_END_DEADLINE = Duration.ofSeconds(5);

    @Bean
    McpJsonMapper mcpJsonMapper() {
        return McpJsonDefaults.getMapper();
    }

    @Bean
    SessionGuard sessionGuard(CallerScopes callerScopes) {
        return new SessionGuard(callerScopes);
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
        Object caller = request.attribute(SessionGuard.CALLER_ATTRIBUTE).orElse(null);
        return caller == null ? McpTransportContext.EMPTY : McpTransportContext.create(Map.of(CALLER_KEY, caller));
    }

    /** The server behind Streamable HTTP. */
    @Bean(name = "streamableServer", destroyMethod = "close")
    McpAsyncServer streamableServer(WebMvcStreamableServerTransportProvider streamable) {
        return serverOn(McpServer.async(streamable));
    }

    /** The server behind SSE; it binds each session it opens to the request's caller. */
    @Bean(name = "sseServer", destroyMethod = "close")
    McpAsyncServer sseServer(WebMvcSseServerTransportProvider sse, SessionGuard guard) {
        return serverOn(McpServer.async(new BindingProvider(sse, guard)));
    }

    /**
     * One server's identity and capabilities. Its resources and prompts are empty lists, as the gateway
     * has always answered them; its tools are kept to the gateway's by {@link ToolListSync}.
     */
    private static McpAsyncServer serverOn(McpServer.AsyncSpecification<?> specification) {
        McpAsyncServer server = specification
            .serverInfo("kubemoot-mcp-gateway", serverVersion())
            .capabilities(McpSchema.ServerCapabilities.builder()
                .tools(true).resources(false, true).prompts(true).build())
            .strictToolNameValidation(false)
            .validateToolInputs(false)
            .build();
        log.info("MCP endpoint served by the MCP Java SDK at {}", MCP_PATH);
        return server;
    }

    private static String serverVersion() {
        String version = McpServerConfig.class.getPackage().getImplementationVersion();
        return version == null ? "0.0.0" : version;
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

    private static Mono<McpSchema.CallToolResult> callTool(ToolRouter router, McpAsyncServerExchange exchange,
                                                            McpSchema.CallToolRequest request) {
        // A call with no caller on it (never made through the guard) sees no tools: it fails closed.
        CallerScope scope = exchange.transportContext().get(CALLER_KEY) instanceof CallerScopes.Caller caller
            ? caller.scope() : CallerScope.none();
        return router.callTool(request, scope);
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
            .route(RequestPredicates.GET(MCP_PATH).and(request -> request.headers().firstHeader(SESSION_HEADER) == null),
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

    /** The SSE transport, binding each session it opens to the caller of the request that opened it. */
    private static final class BindingProvider implements McpServerTransportProvider {

        private final WebMvcSseServerTransportProvider delegate;
        private final SessionGuard guard;

        BindingProvider(WebMvcSseServerTransportProvider delegate, SessionGuard guard) {
            this.delegate = delegate;
            this.guard = guard;
        }

        @Override
        public void setSessionFactory(McpServerSession.Factory factory) {
            delegate.setSessionFactory(transport -> {
                McpServerSession session = factory.create(transport);
                if (RequestContextHolder.getRequestAttributes() instanceof ServletRequestAttributes attributes
                        && attributes.getRequest().getAttribute(SessionGuard.CALLER_ATTRIBUTE)
                            instanceof CallerScopes.Caller caller) {
                    guard.bind(session.getId(), caller);
                }
                return session;
            });
        }

        @Override
        public Mono<Void> notifyClients(String method, Object params) {
            return delegate.notifyClients(method, params);
        }

        @Override
        public Mono<Void> closeGracefully() {
            return delegate.closeGracefully();
        }
    }
}
