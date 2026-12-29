package kubemoot.ai.mcpgateway.config;

public class AdminPortConfig {
    @ConditionalOnProperty("mcp.gateway.callers.verify")
    public Object callerFilter(Object callers) {
        return new CallerFilter();
    }
}
