package ai.kubemoot.agent.mcp;

import ai.kubemoot.agent.config.AgentProperties;
import ai.kubemoot.agent.gateway.GatewayClient;
import ai.kubemoot.agent.requester.Caller;
import ai.kubemoot.agent.requester.Principal;
import ai.kubemoot.agent.util.Stopwatch;
import org.junit.jupiter.api.Test;

import java.time.Instant;
import java.util.List;
import java.util.Optional;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.ArgumentMatchers.anyString;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.never;
import static org.mockito.Mockito.times;
import static org.mockito.Mockito.verify;
import static org.mockito.Mockito.when;

/**
 * An agent that serves a person is offered what the gateway lists for that person, less what the
 * agent does not declare. The list is kept briefly per (conversation, principal) and never shared
 * between people; when the gateway cannot answer, only tools that are the same for everyone are offered.
 */
class McpClientServicePersonToolsTest {

    private static final String SEARCH = "search";
    private static final String ASK = "ask_experts";
    private static final String PODS = "get_pods";

    private GatewayClient gateway;

    private static GatewayClient.ToolInfo tool(String name, boolean perPerson) {
        return new GatewayClient.ToolInfo(name, name, null, perPerson ? "oreilly" : "cluster", perPerson);
    }

    private static final List<GatewayClient.ToolInfo> SHARED = List.of(tool(SEARCH, true), tool(ASK, true), tool(PODS, false));

    private McpClientService service(List<String> enabled) {
        var props = mock(AgentProperties.class);
        var gatewayProps = mock(AgentProperties.Gateway.class);
        when(props.gateway()).thenReturn(gatewayProps);
        when(gatewayProps.enabled()).thenReturn(true);
        when(gatewayProps.endpoint()).thenReturn(Optional.of("http://gateway:8080"));
        when(props.mcpServers()).thenReturn(Optional.empty());
        when(props.enabledTools()).thenReturn(enabled.isEmpty() ? Optional.empty() : Optional.of(enabled));
        when(props.disabledTools()).thenReturn(Optional.empty());
        gateway = mock(GatewayClient.class);
        when(gateway.isConfigured()).thenReturn(true);
        when(gateway.listTools()).thenReturn(SHARED);
        var service = new McpClientService(props);
        service.gatewayClient = gateway;
        service.initialize();
        return service;
    }

    private static Caller person(String conversation, String id) {
        return new Caller(conversation, new Principal("subscriber", "oidc", id, null));
    }

    private void gatewayListsFor(String conversation, String principal, GatewayClient.ToolInfo... tools) {
        when(gateway.listToolsFor(conversation, principal)).thenReturn(Optional.of(List.of(tools)));
    }

    private static List<String> names(McpClientService service, Caller caller, Instant now) {
        return service.getToolSpecifications(caller, now).keySet().stream().map(s -> s.name()).sorted().toList();
    }

    @Test
    void eachPersonIsOfferedTheToolsTheGatewayListsForThem() {
        var service = service(List.of());
        gatewayListsFor("c-a", "alice", tool(SEARCH, true), tool(ASK, true), tool(PODS, false));
        gatewayListsFor("c-b", "bob", tool(SEARCH, true), tool(PODS, false));
        var now = Stopwatch.monotonicNow();

        assertEquals(List.of(PODS, ASK, SEARCH).stream().sorted().toList(), names(service, person("c-a", "alice"), now));
        assertEquals(List.of(PODS, SEARCH), names(service, person("c-b", "bob"), now));
    }

    @Test
    void theAgentsDeclaredToolsAreTheIntersectionWithThePersonsTools() {
        var service = service(List.of(ASK, PODS));
        gatewayListsFor("c-b", "bob", tool(SEARCH, true), tool(PODS, false));

        assertEquals(List.of(PODS), names(service, person("c-b", "bob"), Stopwatch.monotonicNow()),
                "ask_experts is declared but not the person's, so it is absent");
    }

    @Test
    void aPersonsListIsKeptForAMinuteAndThenAskedAgain() {
        var service = service(List.of());
        gatewayListsFor("c-b", "bob", tool(PODS, false));
        var now = Stopwatch.monotonicNow();

        names(service, person("c-b", "bob"), now);
        names(service, person("c-b", "bob"), now.plusSeconds(59));
        verify(gateway, times(1)).listToolsFor("c-b", "bob");
        names(service, person("c-b", "bob"), now.plus(McpClientService.PERSON_TOOL_LIST_TTL).plusSeconds(1));

        verify(gateway, times(2)).listToolsFor("c-b", "bob");
    }

    @Test
    void aListIsKeyedByTheConversationAndThePrincipalTogether() {
        var service = service(List.of());
        gatewayListsFor("c-a", "alice", tool(ASK, true));
        when(gateway.listToolsFor("c-b", "alice")).thenReturn(Optional.of(List.of(tool(PODS, false))));
        var now = Stopwatch.monotonicNow();

        assertEquals(List.of(ASK), names(service, person("c-a", "alice"), now));
        assertEquals(List.of(PODS), names(service, person("c-b", "alice"), now),
                "the same principal on another conversation is asked about again, never served the first answer");
    }

    @Test
    void whenTheGatewayCannotAnswerAndNothingIsKnownOnlyToolsThatAreTheSameForEveryoneAreOffered() {
        var service = service(List.of());
        when(gateway.listToolsFor(anyString(), anyString())).thenReturn(Optional.empty());

        assertEquals(List.of(PODS), names(service, person("c-b", "bob"), Stopwatch.monotonicNow()),
                "the shared list's per-person tools are not offered on a failure");
    }

    @Test
    void whenTheGatewayCannotAnswerThePersonsEarlierListIsUsedForFiveMinutesAndNoLonger() {
        var service = service(List.of());
        gatewayListsFor("c-a", "alice", tool(ASK, true), tool(PODS, false));
        var now = Stopwatch.monotonicNow();
        names(service, person("c-a", "alice"), now);
        when(gateway.listToolsFor("c-a", "alice")).thenReturn(Optional.empty());

        assertEquals(List.of(PODS, ASK).stream().sorted().toList(),
                names(service, person("c-a", "alice"), now.plus(McpClientService.PERSON_TOOL_LIST_TTL).plusSeconds(1)));
        assertEquals(List.of(PODS), names(service, person("c-a", "alice"),
                now.plus(McpClientService.PERSON_TOOL_LIST_STALE).plusSeconds(1)));
    }

    @Test
    void aCallerWithNoVerifiedPersonGetsTheSharedListAndTheGatewayIsNotAsked() {
        var service = service(List.of());
        var now = Stopwatch.monotonicNow();
        var all = List.of(PODS, ASK, SEARCH).stream().sorted().toList();

        assertEquals(all, names(service, null, now));
        assertEquals(all, names(service, new Caller("c-1", new Principal("anonymous", null, null, null)), now));
        assertEquals(all, names(service, new Caller("c-1", null), now));
        assertEquals(all, names(service, new Caller("", person("x", "alice").principal()), now));
        verify(gateway, never()).listToolsFor(anyString(), anyString());
    }

    @Test
    void servesPersonNeedsAGatewayAndAVerifiedPrincipalAndAConversation() {
        var service = service(List.of());

        assertTrue(service.servesPerson(person("c-1", "alice")));
        assertFalse(service.servesPerson(null));
        assertFalse(service.servesPerson(new Caller("c-1", new Principal("anonymous", null, null, null))));
        assertFalse(service.servesPerson(new Caller("c-1", new Principal("subscriber", "oidc", " ", null))));
    }
}
