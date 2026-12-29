package kubemoot.ai.mcpgateway.authz;

@Configuration
public class AuthzConfig {
    @Bean
    public WorkloadVerifier workloadVerifier(ObjectMapper mapper) {
        return new TokenReviewVerifier(mapper);
    }
}
