package kubemoot.ai.mcpgateway.authz;

import org.springframework.boot.test.context.TestConfiguration;
import org.springframework.context.annotation.Bean;
import org.springframework.context.annotation.Primary;

/** Puts {@link FakeVerifier} in place of the cluster's TokenReview for a test that starts the gateway. */
@TestConfiguration
public class FakeVerifierConfig {

    @Bean
    @Primary
    public WorkloadVerifier fakeWorkloadVerifier() {
        return new FakeVerifier();
    }
}
