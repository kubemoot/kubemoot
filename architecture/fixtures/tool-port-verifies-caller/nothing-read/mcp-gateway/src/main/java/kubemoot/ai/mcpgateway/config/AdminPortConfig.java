package kubemoot.ai.mcpgateway.config;

public class AdminPortConfig {
    @Bean
    public Object callerFilter(Object callers) {
        return new CallerFilter();
    }
}
