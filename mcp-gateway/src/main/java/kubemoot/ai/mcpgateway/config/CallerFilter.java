package kubemoot.ai.mcpgateway.config;

import com.fasterxml.jackson.databind.ObjectMapper;
import jakarta.servlet.FilterChain;
import jakarta.servlet.ServletException;
import jakarta.servlet.http.HttpServletRequest;
import jakarta.servlet.http.HttpServletResponse;
import kubemoot.ai.mcpgateway.authz.Refusal;
import kubemoot.ai.mcpgateway.service.CallerScopes;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.http.HttpHeaders;
import org.springframework.web.filter.OncePerRequestFilter;

import java.io.IOException;
import java.util.Collections;

/**
 * Admits each request by its verified caller ({@link CallerScopes#admit}) before any route sees it,
 * and leaves the caller on the request for the routes to read. Every path is checked but the
 * health and info probes, so a route added later is checked too.
 */
public class CallerFilter extends OncePerRequestFilter {

    private static final Logger log = LoggerFactory.getLogger(CallerFilter.class);
    private static final String HEALTH = "/actuator/health";
    private static final String INFO = "/actuator/info";

    private final CallerScopes callers;
    private final ObjectMapper mapper;

    public CallerFilter(CallerScopes callers, ObjectMapper mapper) {
        this.callers = callers;
        this.mapper = mapper;
    }

    @Override
    protected boolean shouldNotFilter(HttpServletRequest request) {
        String path = AdminAccessFilter.normalize(request);
        return path != null && (path.equals(HEALTH) || path.startsWith(HEALTH + "/") || path.equals(INFO));
    }

    @Override
    protected void doFilterInternal(HttpServletRequest request, HttpServletResponse response, FilterChain chain)
            throws ServletException, IOException {
        try {
            request.setAttribute(CallerScopes.CALLER_ATTRIBUTE, callers.admit(headersOf(request)));
        } catch (Refusal refusal) {
            refuse(response, refusal);
            return;
        }
        chain.doFilter(request, response);
    }

    private static HttpHeaders headersOf(HttpServletRequest request) {
        HttpHeaders headers = new HttpHeaders();
        Collections.list(request.getHeaders(HttpHeaders.AUTHORIZATION))
                .forEach(value -> headers.add(HttpHeaders.AUTHORIZATION, value));
        return headers;
    }

    private void refuse(HttpServletResponse response, Refusal refusal) throws IOException {
        log.warn("Request refused ({}): {}", refusal.status(), refusal.getMessage());
        response.setStatus(refusal.status());
        if (refusal.status() == HttpServletResponse.SC_UNAUTHORIZED) {
            response.setHeader(HttpHeaders.WWW_AUTHENTICATE, "Bearer");
        }
        response.setContentType("application/json");
        response.getWriter().write(mapper.writeValueAsString(Collections.singletonMap("error", refusal.getMessage())));
    }
}
