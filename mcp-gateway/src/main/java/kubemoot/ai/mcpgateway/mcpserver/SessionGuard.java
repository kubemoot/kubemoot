package kubemoot.ai.mcpgateway.mcpserver;

import kubemoot.ai.mcpgateway.config.McpWire;
import kubemoot.ai.mcpgateway.service.CallerScopes;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.http.HttpMethod;
import org.springframework.http.HttpStatus;
import org.springframework.web.servlet.function.HandlerFilterFunction;
import org.springframework.web.servlet.function.ServerRequest;
import org.springframework.web.servlet.function.ServerResponse;

import java.util.ArrayList;
import java.util.List;
import java.util.Optional;

/**
 * Who may reach the MCP endpoint, and whose each session is. Every request is admitted by
 * {@link CallerScopes#admit}: with callers configured, one that names none is refused (401), so a
 * pod that sends nothing gets nothing. A session is bound to the caller that opened it, and a request
 * naming it, by header or by query parameter, from any other caller is refused (403). The SDK
 * transports run behind this filter and know nothing of either rule. Sessions are bound by the
 * transport wrappers that open them ({@link BoundTransports}); the guard never adopts one.
 */
final class SessionGuard {

    static final String CALLER_ATTRIBUTE = SessionGuard.class.getName() + ".caller";

    private static final Logger log = LoggerFactory.getLogger(SessionGuard.class);
    private static final String SESSION_PARAM = "sessionId";

    private final CallerScopes callerScopes;
    private final SessionBindings bindings = new SessionBindings();

    SessionGuard(CallerScopes callerScopes) {
        this.callerScopes = callerScopes;
    }

    HandlerFilterFunction<ServerResponse, ServerResponse> filter() {
        return (request, next) -> {
            Optional<CallerScopes.Caller> caller = callerScopes.admit(request.headers().asHttpHeaders());
            if (caller.isEmpty()) {
                return ServerResponse.status(HttpStatus.UNAUTHORIZED).body("the request names no caller");
            }
            List<String> sessionIds = sessionIdsOf(request);
            if (namesAnotherCallersSession(sessionIds, caller.get().subject())) {
                log.warn("A request for a session another caller opened was refused");
                return ServerResponse.status(HttpStatus.FORBIDDEN).body("the session was opened by another caller");
            }
            request.attributes().put(CALLER_ATTRIBUTE, caller.get());
            ServerResponse response = next.handle(request);
            endBindingsOf(request, response);
            return response;
        };
    }

    /** Every session a request names: its header (Streamable HTTP) and its query parameter (SSE). */
    private static List<String> sessionIdsOf(ServerRequest request) {
        List<String> ids = new ArrayList<>(2);
        String header = request.headers().firstHeader(McpWire.SESSION_HEADER);
        if (header != null) {
            ids.add(header);
        }
        request.param(SESSION_PARAM).ifPresent(ids::add);
        return ids;
    }

    /** Whether any session the request names was opened by someone else: one junk id cannot hide another. */
    private boolean namesAnotherCallersSession(List<String> sessionIds, String subject) {
        return sessionIds.stream()
            .anyMatch(id -> bindings.opener(id).filter(opener -> !opener.equals(subject)).isPresent());
    }

    /** A session the SDK has deleted, or answers as unknown (404), has no binding left to keep. */
    private void endBindingsOf(ServerRequest request, ServerResponse response) {
        boolean deleted = HttpMethod.DELETE.equals(request.method()) && response.statusCode().is2xxSuccessful();
        if (deleted || response.statusCode().isSameCodeAs(HttpStatus.NOT_FOUND)) {
            bindings.release(sessionActedOn(request));
        }
    }

    /**
     * The one session the route acts on: the query parameter on the SSE messages route, the header on
     * the Streamable route. An id the route does not use never ends a binding, so a request cannot
     * release another session by naming it in the wrong place.
     */
    private static String sessionActedOn(ServerRequest request) {
        if (McpServerConfig.MESSAGES_PATH.equals(request.path())) {
            return request.param(SESSION_PARAM).orElse(null);
        }
        return request.headers().firstHeader(McpWire.SESSION_HEADER);
    }

    /** Binds a session to the caller of the request that opened it, for the life of the session object. */
    void bind(String sessionId, CallerScopes.Caller caller, Object session) {
        bindings.bind(sessionId, caller.subject(), session);
        log.info("MCP session opened");
    }

    /** The bindings whose sessions are still alive. */
    int boundSessions() {
        return bindings.size();
    }

    SessionBindings bindings() {
        return bindings;
    }
}
