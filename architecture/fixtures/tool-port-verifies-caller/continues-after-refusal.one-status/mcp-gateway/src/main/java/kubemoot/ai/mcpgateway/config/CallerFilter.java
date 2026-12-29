package kubemoot.ai.mcpgateway.config;

public class CallerFilter {
    private static final String HEALTH = "/actuator/health";
    private static final String INFO = "/actuator/info";

    protected boolean shouldNotFilter(HttpServletRequest request) {
        String path = AdminAccessFilter.normalize(request);
        return path != null && (path.equals(HEALTH) || path.startsWith(HEALTH + "/") || path.equals(INFO));
    }

    protected void doFilterInternal(HttpServletRequest request, HttpServletResponse response, FilterChain chain)
            throws ServletException, IOException {
        try {
            request.setAttribute(CallerScopes.CALLER_ATTRIBUTE, callers.admit(headersOf(request)));
        } catch (Refusal refusal) {
            refuse(response, refusal);
            if (refusal.status() == 401) {
                return;
            }
        }
        chain.doFilter(request, response);
    }
}
