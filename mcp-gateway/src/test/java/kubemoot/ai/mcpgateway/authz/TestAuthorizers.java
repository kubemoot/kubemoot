package kubemoot.ai.mcpgateway.authz;

import com.fasterxml.jackson.databind.ObjectMapper;

/** An authorizer for tests of routing: a token that names a registered account whose agents may call every tool. */
public final class TestAuthorizers {

    /** The Authorization header the authorizer of {@link #anyCaller()} accepts. */
    public static final String BEARER = "Bearer test-token";

    private TestAuthorizers() {
    }

    public static ToolCallAuthorizer anyCaller() {
        CallerRegistry registry = new CallerRegistry();
        try {
            registry.replace(new ObjectMapper().readTree(
                "{\"callers\":[{\"namespace\":\"ns\",\"serviceAccount\":\"agents\",\"crew\":\"crew\",\"agents\":[{}]}]}"));
        } catch (java.io.IOException e) {
            throw new IllegalStateException(e);
        }
        WorkloadVerifier verifier = token -> new WorkloadVerifier.Identity("ns", "agents");
        return new ToolCallAuthorizer(verifier, registry, new ToolListPolicy());
    }
}
