package kubemoot.ai.mcpgateway.mcpserver;

import kubemoot.ai.mcpgateway.service.CallerScopes;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.http.HttpMethod;
import org.springframework.http.HttpStatus;
import org.springframework.web.servlet.function.HandlerFilterFunction;
import org.springframework.web.servlet.function.ServerRequest;
import org.springframework.web.servlet.function.ServerResponse;

import java.util.Map;
import java.util.Optional;
import java.util.concurrent.ConcurrentHashMap;

/**
 * Who may reach the MCP endpoint, and whose each session is. Every request is admitted by
 * {@link CallerScopes#admit}: with callers configured, one that names none is refused (401), so a
 * pod that sends nothing gets nothing. A session is bound to the caller that opened it, and a request
 * for it from any other caller is refused (403). The SDK transports run behind this filter and
 * know nothing of either rule.
 */
final class SessionGuard {

    static final String CALLER_ATTRIBUTE = SessionGuard.class.getName() + ".caller";

    private static final Logger log = LoggerFactory.getLogger(SessionGuard.class);
    private static final String SESSION_HEADER = "Mcp-Session-Id";
    private static final String SESSION_PARAM = "sessionId";

    private final CallerScopes callerScopes;
    /** The caller each session was opened by (Streamable HTTP and SSE alike). */
    private final Map<String, String> sessionSubjects = new ConcurrentHashMap<>();

    SessionGuard(CallerScopes callerScopes) {
        this.callerScopes = callerScopes;
    }

    HandlerFilterFunction<ServerResponse, ServerResponse> filter() {
        return (request, next) -> {
            Optional<CallerScopes.Caller> caller = callerScopes.admit(request.headers().asHttpHeaders());
            if (caller.isEmpty()) {
                return ServerResponse.status(HttpStatus.UNAUTHORIZED).body("the request names no caller");
            }
            String sessionId = sessionIdOf(request);
            String opener = sessionId == null ? null : sessionSubjects.get(sessionId);
            if (opener != null && !opener.equals(caller.get().subject())) {
                log.warn("A request for a session another caller opened was refused");
                return ServerResponse.status(HttpStatus.FORBIDDEN).body("the session was opened by another caller");
            }
            request.attributes().put(CALLER_ATTRIBUTE, caller.get());
            ServerResponse response = next.handle(request);
            noteSession(request, response, sessionId, caller.get());
            return response;
        };
    }

    /** The session a request is for: its header (Streamable HTTP) or its query parameter (SSE). */
    private static String sessionIdOf(ServerRequest request) {
        String header = request.headers().firstHeader(SESSION_HEADER);
        return header != null ? header : request.param(SESSION_PARAM).orElse(null);
    }

    private void noteSession(ServerRequest request, ServerResponse response, String sessionId,
                             CallerScopes.Caller caller) {
        if (HttpMethod.DELETE.equals(request.method()) && sessionId != null) {
            if (response.statusCode().is2xxSuccessful()) {
                sessionSubjects.remove(sessionId);
            }
            return;
        }
        String opened = response.headers().getFirst(SESSION_HEADER);
        if (opened != null && response.statusCode().is2xxSuccessful()) {
            if (sessionSubjects.putIfAbsent(opened, caller.subject()) == null) {
                log.info("MCP session opened");
            }
        } else if (sessionId != null && response.statusCode().is2xxSuccessful()) {
            // A session the gateway has no opener for (an SSE session opened before the binding was
            // known) belongs to the first caller that uses it.
            sessionSubjects.putIfAbsent(sessionId, caller.subject());
        }
    }

    /** Binds an SSE session to the caller of the request that opened it. */
    void bind(String sessionId, CallerScopes.Caller caller) {
        sessionSubjects.put(sessionId, caller.subject());
        log.info("MCP session opened");
    }

    /** Forgets a closed session. */
    void forget(String sessionId) {
        sessionSubjects.remove(sessionId);
    }
}
