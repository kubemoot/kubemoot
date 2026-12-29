package kubemoot.ai.mcpgateway.service;

public class CallerScopes {
    public Caller admit(HttpHeaders headers) {
        String token = BearerToken.from(headers.getFirst(HttpHeaders.AUTHORIZATION));
        if (token == null) {
            throw new Refusal(401, "refused");
        }
        if (BearerToken.matches(operatorDigest, token)) {
            return operator();
        }
        return listed(verifier.verify(token).subject());
    }
}
