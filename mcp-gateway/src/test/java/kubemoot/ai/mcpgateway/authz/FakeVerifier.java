package kubemoot.ai.mcpgateway.authz;

/**
 * A verifier for tests, with no cluster: the token is the account's Kubernetes user name, and any
 * other token is refused as a TokenReview would refuse it.
 */
public final class FakeVerifier implements WorkloadVerifier {

    @Override
    public Identity verify(String bearerToken) {
        Identity identity = Identity.of(bearerToken);
        if (identity == null) {
            throw new Refusal(401, "refused: the token is not valid");
        }
        return identity;
    }
}
