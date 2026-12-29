package kubemoot.ai.mcpgateway.authz;

/**
 * Says which workload makes a request, from the credential the request carries. This is the seam
 * for identity: a Kubernetes ServiceAccount token checked by TokenReview
 * ({@link TokenReviewVerifier}); another source of workload identity (an actor token) is a second
 * implementation, with no change to the callers list or the controllers.
 */
@FunctionalInterface
public interface WorkloadVerifier {

    /**
     * The workload a bearer token proves.
     *
     * @param bearerToken the token as presented, without the scheme
     * @return the account the token belongs to
     * @throws Refusal 401 when the token is not valid for this gateway, 503 when it could not be checked
     */
    Identity verify(String bearerToken);

    /** A verified ServiceAccount: the namespace and name the token was issued to. */
    record Identity(String namespace, String serviceAccount) {

        private static final String USER_PREFIX = "system:serviceaccount:";

        /** The Kubernetes user name of the account, the form the callers list is keyed by. */
        public String subject() {
            return USER_PREFIX + namespace + ":" + serviceAccount;
        }

        /** The account a Kubernetes user name stands for, or null when it is not a ServiceAccount's. */
        static Identity of(String userName) {
            if (!userName.startsWith(USER_PREFIX)) {
                return null;
            }
            String[] parts = userName.substring(USER_PREFIX.length()).split(":", -1);
            if (parts.length != 2 || parts[0].isEmpty() || parts[1].isEmpty()) {
                return null;
            }
            return new Identity(parts[0], parts[1]);
        }
    }
}
