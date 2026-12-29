package kubemoot.ai.mcpgateway.config;

public class AdminPortConfig {
    @Bean
    @ConditionalOnProperty("mcp.gateway.callers.verify")
    public Object callerFilter(Object callers) {
        return new CallerFilter();
    }
}
