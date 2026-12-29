package kubemoot.ai.mcpgateway.authz;

import com.fasterxml.jackson.databind.ObjectMapper;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.context.annotation.Bean;
import org.springframework.context.annotation.Configuration;

import java.nio.file.Path;
import java.time.Clock;

/**
 * Wires the verification of callers: ServiceAccount tokens checked with the cluster's TokenReview.
 * No setting turns it off. The three addresses default to what every pod has mounted; a wrong one
 * refuses every request.
 */
@Configuration
public class AuthzConfig {

    /** The audience of the token a caller presents to this gateway. */
    public static final String AUDIENCE = "kubemoot-mcp-gateway";

    @Bean
    public WorkloadVerifier workloadVerifier(
            ObjectMapper mapper,
            @Value("${mcp.gateway.authz.api-server:https://kubernetes.default.svc}") String apiServer,
            @Value("${mcp.gateway.authz.token-file:/var/run/secrets/kubernetes.io/serviceaccount/token}") String tokenFile,
            @Value("${mcp.gateway.authz.ca-file:/var/run/secrets/kubernetes.io/serviceaccount/ca.crt}") String caFile) {
        TokenReviewer reviewer = new KubernetesTokenReviewer(mapper, apiServer, Path.of(tokenFile), Path.of(caFile));
        return new TokenReviewVerifier(reviewer, AUDIENCE, mapper, Clock.systemUTC());
    }
}
