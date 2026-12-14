package kubemoot.ai.mcpgateway.authz;

import com.fasterxml.jackson.databind.ObjectMapper;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.boot.autoconfigure.condition.ConditionalOnMissingBean;
import org.springframework.context.annotation.Bean;
import org.springframework.context.annotation.Configuration;

import java.nio.file.Path;
import java.time.Clock;
import java.time.Duration;

/**
 * Wires the per-call authorization: the verifier that checks ServiceAccount tokens with the
 * cluster's TokenReview, the registry the operator fills, and the default policy (the crew's tool
 * lists). A policy bean of another kind replaces the default.
 */
@Configuration
public class AuthzConfig {

    /** The audience of the token an agent presents to this gateway. */
    public static final String AUDIENCE = "kubemoot-mcp-gateway";

    @Bean
    public CallerRegistry callerRegistry() {
        return new CallerRegistry();
    }

    @Bean
    @ConditionalOnMissingBean(ToolCallPolicy.class)
    public ToolCallPolicy toolCallPolicy() {
        return new ToolListPolicy();
    }

    @Bean
    @ConditionalOnMissingBean(WorkloadVerifier.class)
    public WorkloadVerifier workloadVerifier(
            ObjectMapper mapper,
            @Value("${mcp.gateway.authz.audience:" + AUDIENCE + "}") String audience,
            @Value("${mcp.gateway.authz.api-server:https://kubernetes.default.svc}") String apiServer,
            @Value("${mcp.gateway.authz.token-file:/var/run/secrets/kubernetes.io/serviceaccount/token}") String tokenFile,
            @Value("${mcp.gateway.authz.ca-file:/var/run/secrets/kubernetes.io/serviceaccount/ca.crt}") String caFile,
            @Value("${mcp.gateway.authz.cache-seconds:60}") long cacheSeconds) {
        TokenReviewer reviewer = new KubernetesTokenReviewer(mapper, apiServer, Path.of(tokenFile), Path.of(caFile));
        return new TokenReviewVerifier(reviewer, audience, mapper, Clock.systemUTC(), Duration.ofSeconds(cacheSeconds));
    }

    @Bean
    public ToolCallAuthorizer toolCallAuthorizer(WorkloadVerifier verifier, CallerRegistry registry, ToolCallPolicy policy) {
        return new ToolCallAuthorizer(verifier, registry, policy);
    }
}
