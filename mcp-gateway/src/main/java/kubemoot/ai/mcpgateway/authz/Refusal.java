package kubemoot.ai.mcpgateway.authz;

/**
 * A request the gateway will not serve, and why. The status is 401 for a caller that is not
 * identified, 403 for one that is identified and not allowed, and 503 when the gateway cannot
 * decide (it fails closed). The message is one sentence written for a crew designer and an agent:
 * what was refused and why, never a token.
 */
public class Refusal extends RuntimeException {

    private static final long serialVersionUID = 1L;

    private final int status;

    public Refusal(int status, String message) {
        super(message);
        this.status = status;
    }

    public Refusal(int status, String message, Throwable cause) {
        super(message, cause);
        this.status = status;
    }

    public int status() {
        return status;
    }
}
