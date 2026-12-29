package kubemoot.ai.mcpgateway.authz;

import com.fasterxml.jackson.databind.ObjectMapper;
import org.junit.jupiter.api.Test;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertInstanceOf;
import static org.junit.jupiter.api.Assertions.assertThrows;

/** The gateway verifies callers with TokenReview, and refuses everyone where it cannot ask. */
class TokenReviewerWiringTest {

    @Test
    void theVerifierIsTheClustersTokenReviewAndFailsClosedWithoutOne() {
        WorkloadVerifier verifier = new AuthzConfig().workloadVerifier(new ObjectMapper(),
                "https://127.0.0.1:1", "/nonexistent/token", "/nonexistent/ca.crt");

        assertInstanceOf(TokenReviewVerifier.class, verifier);
        assertEquals(503, assertThrows(Refusal.class, () -> verifier.verify("h.e30.s")).status());
    }
}
