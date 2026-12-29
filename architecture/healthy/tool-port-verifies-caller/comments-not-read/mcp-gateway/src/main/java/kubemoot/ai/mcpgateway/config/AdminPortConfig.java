package kubemoot.ai.mcpgateway.config;

public class AdminPortConfig {
    public Object callerFilter(Object callers) {
        return new CallerFilter();
    }
}
