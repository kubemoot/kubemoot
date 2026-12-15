package kubemoot.ai.mcpgateway.mcpserver;

import com.fasterxml.jackson.databind.ObjectMapper;
import kubemoot.ai.mcpgateway.config.McpGatewayProperties;
import kubemoot.ai.mcpgateway.config.McpWire;
import kubemoot.ai.mcpgateway.service.CallerScopes;
import org.junit.jupiter.api.Test;
import org.springframework.http.HttpStatus;
import org.springframework.mock.web.MockHttpServletRequest;
import org.springframework.web.servlet.function.HandlerFunction;
import org.springframework.web.servlet.function.ServerRequest;
import org.springframework.web.servlet.function.ServerResponse;

import java.lang.ref.WeakReference;
import java.util.List;
import java.util.concurrent.atomic.AtomicInteger;

import static org.junit.jupiter.api.Assertions.assertEquals;

/** Who the guard lets reach a session: the opener only, however the request names the session. */
class SessionGuardTest {

    private static final String HEADER = "x-kubemoot-caller";
    private static final String ONE = "system:serviceaccount:crew-a:agent-one";
    private static final String TWO = "system:serviceaccount:crew-a:agent-two";
    private static final String SSE_SESSION = "sse-session";
    private static final String HTTP_SESSION = "http-session";
    private static final String JUNK = "no-such-session";
    private static final String SESSION_PARAM = "sessionId";

    private final AtomicInteger reached = new AtomicInteger();
    private final SessionGuard guard = new SessionGuard(callerScopes());

    private static CallerScopes callerScopes() {
        var properties = new McpGatewayProperties();
        properties.getCallers().setHeader(HEADER);
        return new CallerScopes(properties, new ObjectMapper());
    }

    private CallerScopes.Caller caller(String subject) {
        return new CallerScopes.Caller(subject, null);
    }

    private ServerRequest request(String method, String caller, String sessionHeader, String sessionParam) {
        return request("/mcp", method, caller, sessionHeader, sessionParam);
    }

    private ServerRequest request(String path, String method, String caller, String sessionHeader,
                                  String sessionParam) {
        var servlet = new MockHttpServletRequest(method, path);
        if (caller != null) {
            servlet.addHeader(HEADER, caller);
        }
        if (sessionHeader != null) {
            servlet.addHeader(McpWire.SESSION_HEADER, sessionHeader);
        }
        if (sessionParam != null) {
            servlet.setParameter(SESSION_PARAM, sessionParam);
        }
        return ServerRequest.create(servlet, List.of());
    }

    private ServerResponse run(ServerRequest request, HttpStatus answer) throws Exception {
        HandlerFunction<ServerResponse> next = served -> {
            reached.incrementAndGet();
            return ServerResponse.status(answer).build();
        };
        return guard.filter().filter(request, next);
    }

    @Test
    void aRequestThatNamesNoCallerIsRefusedBeforeTheSdkSeesIt() throws Exception {
        assertEquals(HttpStatus.UNAUTHORIZED, run(request("POST", null, null, null), HttpStatus.OK).statusCode());
        assertEquals(0, reached.get());
    }

    @Test
    void aJunkSessionHeaderCannotHideAnotherCallersSseSessionNamedInTheQuery() throws Exception {
        guard.bind(SSE_SESSION, caller(ONE), new Object());

        ServerResponse response = run(request("POST", TWO, JUNK, SSE_SESSION), HttpStatus.OK);

        assertEquals(HttpStatus.FORBIDDEN, response.statusCode());
        assertEquals(0, reached.get(), "the SDK never saw the request");
    }

    @Test
    void aJunkQueryCannotHideAnotherCallersStreamableSessionNamedInTheHeader() throws Exception {
        guard.bind(HTTP_SESSION, caller(ONE), new Object());

        assertEquals(HttpStatus.FORBIDDEN,
            run(request("POST", TWO, HTTP_SESSION, JUNK), HttpStatus.OK).statusCode());
        assertEquals(0, reached.get());
    }

    @Test
    void theOpenerIsServedByHeaderAndByQuery() throws Exception {
        Object sse = new Object();
        Object streamable = new Object();
        guard.bind(SSE_SESSION, caller(ONE), sse);
        guard.bind(HTTP_SESSION, caller(ONE), streamable);

        assertEquals(HttpStatus.OK, run(request("POST", ONE, null, SSE_SESSION), HttpStatus.OK).statusCode());
        assertEquals(HttpStatus.OK, run(request("POST", ONE, HTTP_SESSION, null), HttpStatus.OK).statusCode());
        assertEquals(2, reached.get());
    }

    @Test
    void anUnknownSessionIsNeverAdoptedByTheFirstCallerThatUsesIt() throws Exception {
        run(request("POST", ONE, JUNK, null), HttpStatus.OK);

        assertEquals(0, guard.boundSessions(), "a success for an unknown id binds nothing");
        assertEquals(HttpStatus.OK, run(request("POST", TWO, JUNK, null), HttpStatus.OK).statusCode(),
            "no one owns it: the SDK answers it");
    }

    @Test
    void aSessionTheSdkAnswersWithNotFoundLosesItsBinding() throws Exception {
        guard.bind(HTTP_SESSION, caller(ONE), new Object());

        run(request("POST", ONE, HTTP_SESSION, null), HttpStatus.NOT_FOUND);

        assertEquals(0, guard.boundSessions());
    }

    @Test
    void aDeletedSessionLosesItsBindingAndAFailedDeleteKeepsIt() throws Exception {
        guard.bind(HTTP_SESSION, caller(ONE), new Object());

        run(request("DELETE", ONE, HTTP_SESSION, null), HttpStatus.INTERNAL_SERVER_ERROR);
        assertEquals(1, guard.boundSessions(), "a delete that failed leaves the session bound");

        run(request("DELETE", ONE, HTTP_SESSION, null), HttpStatus.OK);
        assertEquals(0, guard.boundSessions());
    }

    @Test
    void anSseSessionTheSdkDroppedLeavesNoBinding() throws Exception {
        WeakReference<Object> session = new WeakReference<>(new Object());
        guard.bindings().bind(SSE_SESSION, ONE, session);
        assertEquals(1, guard.boundSessions());

        session.clear(); // the SDK's SSE provider dropped the session when its stream ended

        assertEquals(0, guard.boundSessions());
        assertEquals(HttpStatus.OK, run(request("POST", TWO, null, SSE_SESSION), HttpStatus.OK).statusCode());
    }

    @Test
    void aCallerCannotClaimTheOperatorsSubjectInTheHeader() throws Exception {
        assertEquals(HttpStatus.UNAUTHORIZED,
            run(request("POST", CallerScopes.OPERATOR_SUBJECT, null, null), HttpStatus.OK).statusCode());
    }

    @Test
    void aDeleteEndsOnlyTheBindingOfTheHeaderNeverOneNamedInTheQuery() throws Exception {
        guard.bind(HTTP_SESSION, caller(ONE), new Object());
        guard.bind(SSE_SESSION, caller(ONE), new Object());

        run(request("DELETE", ONE, HTTP_SESSION, SSE_SESSION), HttpStatus.OK);

        assertEquals(1, guard.boundSessions(), "the id the route did not use keeps its binding");
        assertEquals(HttpStatus.FORBIDDEN, run(request("POST", TWO, null, SSE_SESSION), HttpStatus.OK).statusCode());
    }

    @Test
    void aMessagePostDoesNotReleaseAnotherLiveSessionNamedInTheHeader() throws Exception {
        guard.bind(HTTP_SESSION, caller(ONE), new Object());
        guard.bind(SSE_SESSION, caller(ONE), new Object());

        run(request("/mcp/messages", "POST", ONE, HTTP_SESSION, SSE_SESSION), HttpStatus.NOT_FOUND);

        assertEquals(1, guard.boundSessions(), "only the SSE session the route acted on is released");
        assertEquals(HttpStatus.FORBIDDEN, run(request("POST", TWO, HTTP_SESSION, null), HttpStatus.OK).statusCode());
    }
}
