package kubemoot.ai.mcpgateway.authz;

import org.junit.jupiter.api.Test;

import java.util.List;
import java.util.Set;

import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

/** The default policy is the tool lists alone: enabled entries, disabled entries, and the agents that share an account. */
class ToolListPolicyTest {

    private static final String SERVER = "srv";
    private static final String SEARCH = "search";
    private static final String OTHER_SERVER = "other";

    private final ToolListPolicy policy = new ToolListPolicy();

    private static Caller caller(Caller.ToolLists... agents) {
        return new Caller("ns", "pilot-agents", "pilot", List.of(agents));
    }

    private static Caller.ToolLists lists(List<String> enabled, List<String> disabled) {
        return new Caller.ToolLists(enabled, disabled);
    }

    private boolean allowed(Caller caller, String server, String tool) {
        return policy.decide(new ToolCallPolicy.Request(caller, server, tool, Set.of())).allowed();
    }

    @Test
    void anAgentWithNoEnabledListMayUseEveryToolButADisabledOne() {
        Caller caller = caller(lists(List.of(), List.of("srv/delete", "drop")));
        assertTrue(allowed(caller, SERVER, SEARCH));
        assertFalse(allowed(caller, SERVER, "delete"));
        assertTrue(allowed(caller, OTHER_SERVER, "delete"), "a server-qualified entry names that server's tool only");
        assertFalse(allowed(caller, OTHER_SERVER, "drop"), "a bare entry names the tool on every server");
    }

    @Test
    void anEnabledListLimitsTheCallerToItsEntries() {
        Caller caller = caller(lists(List.of(SEARCH, "srv/read"), List.of()));
        assertTrue(allowed(caller, OTHER_SERVER, SEARCH));
        assertTrue(allowed(caller, SERVER, "read"));
        assertFalse(allowed(caller, OTHER_SERVER, "read"));
        assertFalse(allowed(caller, SERVER, "delete"));
    }

    @Test
    void aDisabledEntryWinsOverAnEnabledOne() {
        Caller caller = caller(lists(List.of(SEARCH), List.of(SEARCH)));
        assertFalse(allowed(caller, SERVER, SEARCH));
    }

    @Test
    void aToolIsAllowedWhenAnyAgentOfTheSharedAccountMayCallIt() {
        Caller caller = caller(lists(List.of(SEARCH), List.of()), lists(List.of("read"), List.of()));
        assertTrue(allowed(caller, SERVER, SEARCH));
        assertTrue(allowed(caller, SERVER, "read"));
        assertFalse(allowed(caller, SERVER, "delete"));
    }

    @Test
    void aDenialNamesTheToolTheServerAndTheCrew() {
        var decision = policy.decide(new ToolCallPolicy.Request(caller(lists(List.of(SEARCH), List.of())), SERVER, "delete", Set.of()));
        assertFalse(decision.allowed());
        assertTrue(decision.reason().contains("delete") && decision.reason().contains(SERVER)
                && decision.reason().contains("pilot"), decision.reason());
    }

    @Test
    void malformedEntriesNameNoToolBeyondTheirOwnText() {
        assertTrue(ToolListPolicy.matches("/x", SERVER, "/x"));
        assertFalse(ToolListPolicy.matches("/x", SERVER, "x"));
        assertTrue(ToolListPolicy.matches("x/", SERVER, "x/"));
    }
}
