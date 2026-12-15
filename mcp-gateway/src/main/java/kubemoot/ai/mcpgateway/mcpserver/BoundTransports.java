package kubemoot.ai.mcpgateway.mcpserver;

import io.modelcontextprotocol.spec.McpServerSession;
import io.modelcontextprotocol.spec.McpServerTransportProvider;
import io.modelcontextprotocol.spec.McpStreamableServerSession;
import io.modelcontextprotocol.spec.McpStreamableServerTransportProvider;
import kubemoot.ai.mcpgateway.service.CallerScopes;
import org.springframework.web.context.request.RequestContextHolder;
import org.springframework.web.context.request.ServletRequestAttributes;
import reactor.core.publisher.Mono;

import java.util.Optional;

/**
 * The SDK transport providers, wrapped so that each session they open is bound to the caller of the
 * request that opened it. A session whose caller cannot be read is closed and never served: the
 * binding fails closed.
 */
final class BoundTransports {

    private BoundTransports() {
    }

    /** The caller the guard admitted for the request being handled on this thread, if there is one. */
    private static Optional<CallerScopes.Caller> callerOfThisRequest() {
        if (RequestContextHolder.getRequestAttributes() instanceof ServletRequestAttributes attributes
                && attributes.getRequest().getAttribute(SessionGuard.CALLER_ATTRIBUTE)
                    instanceof CallerScopes.Caller caller) {
            return Optional.of(caller);
        }
        return Optional.empty();
    }

    /** The SSE transport, binding each session it opens. */
    static final class Sse implements McpServerTransportProvider {

        private final McpServerTransportProvider delegate;
        private final SessionGuard guard;

        Sse(McpServerTransportProvider delegate, SessionGuard guard) {
            this.delegate = delegate;
            this.guard = guard;
        }

        @Override
        public void setSessionFactory(McpServerSession.Factory factory) {
            delegate.setSessionFactory(transport -> {
                McpServerSession session = factory.create(transport);
                Optional<CallerScopes.Caller> caller = callerOfThisRequest();
                if (caller.isEmpty()) {
                    session.closeGracefully().onErrorComplete().subscribe();
                    throw new IllegalStateException("the caller of an SSE session could not be read");
                }
                guard.bind(session.getId(), caller.get(), session);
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

    /** The Streamable HTTP transport, binding each session it opens. */
    static final class Streamable implements McpStreamableServerTransportProvider {

        private final McpStreamableServerTransportProvider delegate;
        private final SessionGuard guard;

        Streamable(McpStreamableServerTransportProvider delegate, SessionGuard guard) {
            this.delegate = delegate;
            this.guard = guard;
        }

        @Override
        public void setSessionFactory(McpStreamableServerSession.Factory factory) {
            delegate.setSessionFactory(request -> {
                McpStreamableServerSession.McpStreamableServerSessionInit init = factory.startSession(request);
                Optional<CallerScopes.Caller> caller = callerOfThisRequest();
                if (caller.isEmpty()) {
                    init.session().closeGracefully().onErrorComplete().subscribe();
                    throw new IllegalStateException("the caller of a Streamable HTTP session could not be read");
                }
                guard.bind(init.session().getId(), caller.get(), init.session());
                return init;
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
