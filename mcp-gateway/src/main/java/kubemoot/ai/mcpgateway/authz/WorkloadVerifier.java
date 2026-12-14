package kubemoot.ai.mcpgateway.authz;

/**
 * Says which workload makes a call, from the credential the call carries. This is the seam for
 * identity: today a Kubernetes ServiceAccount token checked by TokenReview
 * ({@link TokenReviewVerifier}); another source of workload identity (an actor token) is a second
 * implementation, with no change to the policy or the controller.
 */
public interface WorkloadVerifier {

    /**
     * The workload a bearer token proves.
     *
     * @param bearerToken the token as presented, without the scheme
     * @return the account the token belongs to
     * @throws Refusal 401 when the token is not valid for this gateway, 503 when it could not be checked
     */
    Identity verify(String bearerToken) throws Refusal;

    /** A verified ServiceAccount: the namespace and name the token was issued to. */
    record Identity(String namespace, String serviceAccount) {
    }
}
