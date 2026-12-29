package kubemoot.ai.mcpgateway.authz;

@Configuration
public class AuthzConfig {
    @Bean
    @ConditionalOnProperty("mcp.gateway.authz.enabled")
    public WorkloadVerifier workloadVerifier(ObjectMapper mapper) {
        return new TokenReviewVerifier(mapper);
    }
}
