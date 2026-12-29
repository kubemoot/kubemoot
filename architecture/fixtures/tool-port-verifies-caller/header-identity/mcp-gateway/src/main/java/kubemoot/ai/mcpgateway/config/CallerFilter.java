package kubemoot.ai.mcpgateway.config;

public class CallerFilter {
    static final String NAMED = "x-kubemoot-caller";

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
            return;
        }
        chain.doFilter(request, response);
    }
}
