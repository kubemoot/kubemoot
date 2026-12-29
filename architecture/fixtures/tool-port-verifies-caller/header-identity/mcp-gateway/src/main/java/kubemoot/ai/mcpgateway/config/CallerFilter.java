package kubemoot.ai.mcpgateway.config;

public class CallerFilter {
    private static final String HEALTH = "/actuator/health";
    private static final String INFO = "/actuator/info";

    static final String NAMED = "x-kubemoot-caller";

    protected boolean shouldNotFilter(String path) {
        return path.equals(HEALTH) || path.startsWith(HEALTH + "/") || path.equals(INFO);
    }
}
