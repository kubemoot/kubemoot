package kubemoot.ai.mcpgateway.mcpserver;

import com.fasterxml.jackson.databind.ObjectMapper;
import io.modelcontextprotocol.spec.McpServerSession;
import io.modelcontextprotocol.spec.McpServerTransport;
import io.modelcontextprotocol.spec.McpServerTransportProvider;
import io.modelcontextprotocol.spec.McpStreamableServerSession;
import io.modelcontextprotocol.spec.McpStreamableServerTransportProvider;
import kubemoot.ai.mcpgateway.config.McpGatewayProperties;
import kubemoot.ai.mcpgateway.service.CallerScopes;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.Test;
import org.springframework.mock.web.MockHttpServletRequest;
import org.springframework.web.context.request.RequestContextHolder;
import org.springframework.web.context.request.ServletRequestAttributes;
import reactor.core.publisher.Mono;

import java.time.Duration;
import java.util.Map;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.concurrent.atomic.AtomicReference;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.when;

/** Each session a wrapped transport opens is bound to the caller of the request, or closed unserved. */
class BoundTransportsTest {

    private static final String CALLER = "system:serviceaccount:crew-a:agent-one";
    private static final Duration TIMEOUT = Duration.ofSeconds(1);

    private final SessionGuard guard = new SessionGuard(new CallerScopes(new McpGatewayProperties(), new ObjectMapper()));
    private final AtomicBoolean closed = new AtomicBoolean();

    @AfterEach
    void clearRequest() {
        RequestContextHolder.resetRequestAttributes();
    }

    private void requestFrom(String subject) {
        var servlet = new MockHttpServletRequest();
        if (subject != null) {
            servlet.setAttribute(SessionGuard.CALLER_ATTRIBUTE, new CallerScopes.Caller(subject, null));
        }
        RequestContextHolder.setRequestAttributes(new ServletRequestAttributes(servlet));
    }

    private McpServerSession.Factory sseFactory() {
        McpServerTransport transport = mock(McpServerTransport.class);
        when(transport.closeGracefully()).thenReturn(Mono.empty());
        return ignored -> new McpServerSession("sse-1", TIMEOUT, transport, null, Map.of(), Map.of(), () -> {
            closed.set(true);
            return Mono.empty();
        });
    }

    private McpServerSession.Factory wrapSse() {
        AtomicReference<McpServerSession.Factory> wrapped = new AtomicReference<>();
        McpServerTransportProvider delegate = new McpServerTransportProvider() {
            @Override
            public void setSessionFactory(McpServerSession.Factory factory) {
                wrapped.set(factory);
            }

            @Override
            public Mono<Void> notifyClients(String method, Object params) {
                return Mono.empty();
            }

            @Override
            public Mono<Void> closeGracefully() {
                return Mono.empty();
            }
        };
        new BoundTransports.Sse(delegate, guard).setSessionFactory(sseFactory());
        return wrapped.get();
    }

    private McpStreamableServerSession.Factory wrapStreamable() {
        AtomicReference<McpStreamableServerSession.Factory> wrapped = new AtomicReference<>();
        McpStreamableServerTransportProvider delegate = new McpStreamableServerTransportProvider() {
            @Override
            public void setSessionFactory(McpStreamableServerSession.Factory factory) {
                wrapped.set(factory);
            }

            @Override
            public Mono<Void> notifyClients(String method, Object params) {
                return Mono.empty();
            }

            @Override
            public Mono<Void> closeGracefully() {
                return Mono.empty();
            }
        };
        new BoundTransports.Streamable(delegate, guard).setSessionFactory(request ->
            new McpStreamableServerSession.McpStreamableServerSessionInit(
                new McpStreamableServerSession("http-1", null, null, TIMEOUT, Map.of(), Map.of(), () -> {
                    closed.set(true);
                    return Mono.empty();
                }), Mono.empty()));
        return wrapped.get();
    }

    @Test
    void anSseSessionIsBoundToTheCallerOfTheRequestThatOpenedIt() {
        requestFrom(CALLER);

        McpServerSession session = wrapSse().create(mock(McpServerTransport.class));

        assertEquals(CALLER, guard.bindings().opener(session.getId()).orElseThrow());
    }

    @Test
    void anSseSessionWhoseCallerCannotBeReadIsClosedAndNeverBound() {
        requestFrom(null);
        McpServerSession.Factory factory = wrapSse();

        assertThrows(IllegalStateException.class, () -> factory.create(mock(McpServerTransport.class)));

        assertTrue(closed.get(), "the session is closed");
        assertEquals(0, guard.boundSessions());
    }

    @Test
    void anSseSessionOpenedOutsideAnyRequestIsClosedAndNeverBound() {
        McpServerSession.Factory factory = wrapSse();

        assertThrows(IllegalStateException.class, () -> factory.create(mock(McpServerTransport.class)));

        assertTrue(closed.get());
        assertEquals(0, guard.boundSessions());
    }

    @Test
    void aStreamableSessionIsBoundToTheCallerOfTheInitializeRequest() {
        requestFrom(CALLER);

        var init = wrapStreamable().startSession(null);

        assertEquals(CALLER, guard.bindings().opener(init.session().getId()).orElseThrow());
    }

    @Test
    void aStreamableSessionWhoseCallerCannotBeReadIsClosedAndNeverBound() {
        requestFrom(null);
        McpStreamableServerSession.Factory factory = wrapStreamable();

        assertThrows(IllegalStateException.class, () -> factory.startSession(null));

        assertTrue(closed.get(), "the session is closed");
        assertEquals(0, guard.boundSessions());
    }
}
