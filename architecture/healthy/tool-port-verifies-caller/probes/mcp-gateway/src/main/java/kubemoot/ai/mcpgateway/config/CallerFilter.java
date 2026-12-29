package kubemoot.ai.mcpgateway.config;

public class CallerFilter {
    private static final String HEALTH = "/actuator/health";
    private static final String INFO = "/actuator/info";

    protected boolean shouldNotFilter(String path) {
        return path.equals(HEALTH) || path.startsWith(HEALTH + "/") || path.equals(INFO) || path.equals("/actuator/health");
    }
}
