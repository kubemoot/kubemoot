package kubemoot.ai.mcpgateway.authz;

import com.fasterxml.jackson.databind.ObjectMapper;
import org.junit.jupiter.api.Test;

import java.util.Set;

import static org.junit.jupiter.api.Assertions.assertDoesNotThrow;
import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;

/** Every refusal of a call, and the call that is allowed, decided from the token, the registry and the tool list. */
class ToolCallAuthorizerTest {

    private static final String SEARCH = "search";
    private static final String SERVER = "srv";
    private static final String BEARER = "Bearer ";
    private static final String CREW_TOKEN = "crew-token";
    private static final String STRANGER = "stranger";
    private static final String REGISTRY = """
        {"callers":[{"namespace":"ns","serviceAccount":"pilot-agents","crew":"pilot",
          "agents":[{"enabledTools":["search"]}]}]}""";

    private final ObjectMapper mapper = new ObjectMapper();
    private final CallerRegistry registry = new CallerRegistry();

    /** Tokens: "crew-token" is the crew's, "stranger" a valid ServiceAccount of no crew, anything else another audience. */
    private final WorkloadVerifier verifier = token -> switch (token) {
        case CREW_TOKEN -> new WorkloadVerifier.Identity("ns", "pilot-agents");
        case STRANGER -> new WorkloadVerifier.Identity("ns", "somebody-else");
        case "down" -> throw new Refusal(503, "refused: the caller could not be verified");
        default -> throw new Refusal(401, "refused: the token is not valid for the audience kubemoot-mcp-gateway");
    };

    private final ToolCallAuthorizer authorizer = new ToolCallAuthorizer(verifier, registry, new ToolListPolicy());

    private void register(String json) throws Exception {
        registry.replace(mapper.readTree(json));
    }

    private int identifyStatus(String authorization) {
        return assertThrows(Refusal.class, () -> authorizer.identify(authorization)).status();
    }

    @Test
    void aCallWithNoTokenIs401AndSaysWhy() throws Exception {
        register(REGISTRY);
        Refusal refusal = assertThrows(Refusal.class, () -> authorizer.identify(null));
        assertEquals(401, refusal.status());
        assertTrue(refusal.getMessage().contains("no ServiceAccount token"), refusal.getMessage());
        for (String header : new String[] {"", "Bearer", "Bearer ", "Basic abc", "Token crew-token"}) {
            assertEquals(401, identifyStatus(header), header);
        }
    }

    @Test
    void aTokenOfAnotherAudienceIs401() throws Exception {
        register(REGISTRY);
        assertEquals(401, identifyStatus(BEARER + "an-api-server-token"));
    }

    @Test
    void aValidAccountThatIsNotAnAgentOfACrewServedHereIs403() throws Exception {
        register(REGISTRY);
        Refusal refusal = assertThrows(Refusal.class, () -> authorizer.identify(BEARER + STRANGER));
        assertEquals(403, refusal.status());
        assertTrue(refusal.getMessage().contains("ns/somebody-else"), refusal.getMessage());
    }

    @Test
    void anotherCrewsAccountIsA403Too() throws Exception {
        register(REGISTRY.replace("ns\"", "other-ns\""));
        assertEquals(403, identifyStatus(BEARER + CREW_TOKEN));
    }

    @Test
    void noRegistryYetRefusesEveryCallWithAClearError() {
        Refusal refusal = assertThrows(Refusal.class, () -> authorizer.identify(BEARER + CREW_TOKEN));
        assertEquals(503, refusal.status());
        assertTrue(refusal.getMessage().contains("no caller registry yet"), refusal.getMessage());
    }

    @Test
    void aTokenThatCannotBeCheckedIs503() throws Exception {
        register(REGISTRY);
        assertEquals(503, identifyStatus(BEARER + "down"));
    }

    @Test
    void aToolOutsideTheListIs403AndNamesTheTool() throws Exception {
        register(REGISTRY);
        Caller caller = authorizer.identify(BEARER + CREW_TOKEN);
        Refusal refusal = assertThrows(Refusal.class, () -> authorizer.authorize(caller, SERVER, "delete", Set.of()));
        assertEquals(403, refusal.status());
        assertTrue(refusal.getMessage().startsWith("refused: tool delete"), refusal.getMessage());
    }

    @Test
    void aToolInTheListIsAllowed() throws Exception {
        register(REGISTRY);
        Caller caller = authorizer.identify("bearer " + CREW_TOKEN);
        assertEquals("pilot", caller.crew());
        assertDoesNotThrow(() -> authorizer.authorize(caller, SERVER, SEARCH, Set.of("query")));
    }

    /** The operator replaces the registry when enabledTools changes: the next call sees it, with no restart. */
    @Test
    void anEnabledToolsChangeTakesEffectOnTheNextCall() throws Exception {
        register(REGISTRY);
        assertThrows(Refusal.class, () -> authorizer.authorize(authorizer.identify(BEARER + CREW_TOKEN), SERVER, "read", Set.of()));
        register(REGISTRY.replace("[\"search\"]", "[\"search\",\"read\"]"));
        assertDoesNotThrow(() -> authorizer.authorize(authorizer.identify(BEARER + CREW_TOKEN), SERVER, "read", Set.of()));
        register(REGISTRY.replace("\"enabledTools\":[\"search\"]", "\"disabledTools\":[\"search\"]"));
        assertThrows(Refusal.class, () -> authorizer.authorize(authorizer.identify(BEARER + CREW_TOKEN), SERVER, SEARCH, Set.of()));
    }

    @Test
    void thePolicySeamSeesTheCallerTheToolAndTheArgumentNamesOnly() throws Exception {
        var seen = new java.util.concurrent.atomic.AtomicReference<ToolCallPolicy.Request>();
        ToolCallPolicy denyAll = request -> {
            seen.set(request);
            return ToolCallPolicy.Decision.deny("policy says no");
        };
        var custom = new ToolCallAuthorizer(verifier, registry, denyAll);
        register(REGISTRY);
        Caller caller = custom.identify(BEARER + CREW_TOKEN);
        Refusal refusal = assertThrows(Refusal.class, () -> custom.authorize(caller, SERVER, SEARCH, Set.of("query", "limit")));
        assertEquals("refused: policy says no", refusal.getMessage());
        assertEquals(Set.of("query", "limit"), seen.get().argumentNames());
        assertEquals(SERVER, seen.get().server());
        assertEquals("pilot", seen.get().caller().crew());
    }
}
