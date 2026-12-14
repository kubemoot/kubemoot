package kubemoot.ai.mcpgateway.authz;

/** Asks the Kubernetes API server whether a token is valid for an audience. */
public interface TokenReviewer {

    /**
     * The answer of one TokenReview.
     *
     * @param authenticated whether the API server accepts the token for the audience asked
     * @param userName      the Kubernetes user name of the token's subject, empty when not authenticated
     * @param audiences     the audiences the token is valid for among those asked
     */
    record Review(boolean authenticated, String userName, java.util.List<String> audiences) {
    }

    /**
     * @throws Refusal 503 when the API server could not be asked
     */
    Review review(String token, String audience) throws Refusal;
}
