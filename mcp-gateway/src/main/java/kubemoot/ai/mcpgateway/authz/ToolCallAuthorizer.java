package kubemoot.ai.mcpgateway.authz;

import kubemoot.ai.mcpgateway.model.ToolInfo;
import reactor.core.publisher.Mono;
import reactor.core.scheduler.Schedulers;

import java.util.List;
import java.util.Optional;
import java.util.Set;

/**
 * Decides whether one tool call is made. It identifies the caller from the call's bearer token
 * ({@link WorkloadVerifier}), finds it in the caller registry the operator keeps current, and asks
 * the policy ({@link ToolCallPolicy}). Every failure to decide is a refusal: with no token, a token
 * for another audience, an account that is not an agent of a crew served here, no registry yet, or
 * a tool outside the list, the call is not made.
 */
public class ToolCallAuthorizer {

    private static final String BEARER = "bearer ";

    private final WorkloadVerifier verifier;
    private final CallerRegistry registry;
    private final ToolCallPolicy policy;

    public ToolCallAuthorizer(WorkloadVerifier verifier, CallerRegistry registry, ToolCallPolicy policy) {
        this.verifier = verifier;
        this.registry = registry;
        this.policy = policy;
    }

    /**
     * The caller an Authorization header proves.
     *
     * @throws Refusal 401 without a bearer token or with one that is not valid here, 503 with no
     *                 registry yet or when the token could not be checked, 403 for an account the
     *                 registry does not hold
     */
    public Caller identify(String authorization) throws Refusal {
        String token = bearer(authorization);
        if (token == null) {
            throw new Refusal(401, "refused: the call carries no ServiceAccount token (Authorization: Bearer); "
                    + "an agent started before the gateway authorized calls is restarted by the operator on upgrade");
        }
        if (!registry.ready()) {
            throw new Refusal(503, "refused: the gateway has no caller registry yet; the operator sends it when "
                    + "the gateway starts, retry shortly");
        }
        WorkloadVerifier.Identity who = verifier.verify(token);
        Optional<Caller> caller = registry.lookup(who.namespace(), who.serviceAccount());
        return caller.orElseThrow(() -> new Refusal(403, "refused: ServiceAccount " + who.namespace() + "/"
                + who.serviceAccount() + " is not an agent of a crew this gateway serves"));
    }

    /** {@link #identify} off the request thread, because a token review is a blocking call. */
    public Mono<Caller> identifyAsync(String authorization) {
        return Mono.fromCallable(() -> identify(authorization)).subscribeOn(Schedulers.boundedElastic());
    }

    /**
     * The tools of {@code tools} the caller may call: a listing reveals only what the policy would
     * allow, judged without arguments (a listing has none). The meta-tool names in {@code keep} stay.
     */
    public List<ToolInfo> visible(Caller caller, List<ToolInfo> tools, Set<String> keep) {
        return tools.stream()
                .filter(tool -> keep.contains(tool.name()) || offers(caller, tool.serverName(), tool.name()))
                .toList();
    }

    /** Whether the policy lets the caller call this tool of this server. */
    public boolean offers(Caller caller, String server, String tool) {
        return policy.decide(new ToolCallPolicy.Request(caller, server, tool, Set.of())).allowed();
    }

    /**
     * Whether the identified caller may make this call.
     *
     * @throws Refusal 403 with the policy's reason
     */
    public void authorize(Caller caller, String server, String tool, Set<String> argumentNames) throws Refusal {
        ToolCallPolicy.Decision decision = policy.decide(new ToolCallPolicy.Request(caller, server, tool, argumentNames));
        if (!decision.allowed()) {
            throw new Refusal(403, "refused: " + decision.reason());
        }
    }

    private static String bearer(String authorization) {
        if (authorization == null || authorization.length() <= BEARER.length()
                || !authorization.regionMatches(true, 0, BEARER, 0, BEARER.length())) {
            return null;
        }
        String token = authorization.substring(BEARER.length()).strip();
        return token.isEmpty() ? null : token;
    }
}
