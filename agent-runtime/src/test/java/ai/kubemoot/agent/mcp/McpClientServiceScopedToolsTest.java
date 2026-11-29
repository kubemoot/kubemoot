package ai.kubemoot.agent.mcp;

import ai.kubemoot.agent.config.AgentProperties;
import ai.kubemoot.agent.gateway.GatewayClient;
import dev.langchain4j.agent.tool.ToolExecutionRequest;
import org.junit.jupiter.api.Test;

import java.util.List;
import java.util.Map;
import java.util.Optional;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.ArgumentMatchers.anyMap;
import static org.mockito.ArgumentMatchers.anyString;
import static org.mockito.ArgumentMatchers.eq;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.never;
import static org.mockito.Mockito.verify;
import static org.mockito.Mockito.when;

/**
 * Tools are keyed by their server and name. A call goes to the server its tool came from; two servers
 * that offer one name never share a call, and the model sees a prefixed name only when they do.
 */
class McpClientServiceScopedToolsTest {

    private static final String SHARED = "oreilly-mcp";
    private static final String PERSON = "oreilly-person-mcp";
    private static final String SEARCH = "search_oreilly_content";

    private GatewayClient gateway;

    private static GatewayClient.ToolInfo tool(String server, String name) {
        return new GatewayClient.ToolInfo(name, "does " + name, null, server);
    }

    private McpClientService service(List<GatewayClient.ToolInfo> offered, List<String> enabled,
                                     List<String> disabled) {
        var props = mock(AgentProperties.class);
        var gatewayProps = mock(AgentProperties.Gateway.class);
        when(props.gateway()).thenReturn(gatewayProps);
        when(gatewayProps.enabled()).thenReturn(true);
        when(gatewayProps.endpoint()).thenReturn(Optional.of("http://gateway:8080"));
        when(props.mcpServers()).thenReturn(Optional.empty());
        when(props.enabledTools()).thenReturn(enabled.isEmpty() ? Optional.empty() : Optional.of(enabled));
        when(props.disabledTools()).thenReturn(disabled.isEmpty() ? Optional.empty() : Optional.of(disabled));

        gateway = mock(GatewayClient.class);
        when(gateway.isConfigured()).thenReturn(true);
        when(gateway.listTools()).thenReturn(offered);
        when(gateway.callTool(anyString(), anyString(), anyMap(), anyMap()))
                .thenReturn(new GatewayClient.ToolCallResult("t", true, "ok", null));
        when(gateway.callTool(anyString(), anyMap(), anyMap()))
                .thenReturn(new GatewayClient.ToolCallResult("t", true, "ok", null));
        var service = new McpClientService(props);
        service.gatewayClient = gateway;
        service.initialize();
        return service;
    }

    private static List<String> modelNames(McpClientService service) {
        return service.getToolSpecifications().keySet().stream().map(s -> s.name()).sorted().toList();
    }

    private static void call(McpClientService service, String modelName) {
        var entry = service.getToolSpecifications().entrySet().stream()
                .filter(e -> e.getKey().name().equals(modelName)).findFirst().orElseThrow();
        entry.getValue().execute(ToolExecutionRequest.builder().name(modelName).arguments("{}").build(), "m");
    }

    @Test
    void twoServersWithOneNameAreGivenPrefixedNamesAndEachCallReachesItsOwnServer() {
        var service = service(List.of(tool(SHARED, SEARCH), tool(PERSON, SEARCH)), List.of(), List.of());

        assertEquals(List.of(SHARED + "__" + SEARCH, PERSON + "__" + SEARCH), modelNames(service));

        call(service, PERSON + "__" + SEARCH);
        verify(gateway).callTool(eq(PERSON), eq(SEARCH), anyMap(), anyMap());
        verify(gateway, never()).callTool(eq(SHARED), anyString(), anyMap(), anyMap());

        call(service, SHARED + "__" + SEARCH);
        verify(gateway).callTool(eq(SHARED), eq(SEARCH), anyMap(), anyMap());
    }

    @Test
    void thePrefixIsRemovedBeforeTheCallReachesTheServer() {
        var service = service(List.of(tool(SHARED, SEARCH), tool(PERSON, SEARCH)), List.of(), List.of());

        call(service, PERSON + "__" + SEARCH);

        verify(gateway).callTool(eq(PERSON), eq(SEARCH), anyMap(), anyMap());
        verify(gateway, never()).callTool(any(), eq(PERSON + "__" + SEARCH), anyMap(), anyMap());
    }

    @Test
    void aPerPersonCallNeverReachesTheSharedKeyServerWhenTheAgentNamesTheServer() {
        var service = service(List.of(tool(SHARED, SEARCH), tool(PERSON, SEARCH)),
                List.of(PERSON + "/" + SEARCH), List.of());

        assertEquals(List.of(SEARCH), modelNames(service), "one tool is visible, so its name is unchanged");
        call(service, SEARCH);

        verify(gateway).callTool(eq(PERSON), eq(SEARCH), anyMap(), anyMap());
        verify(gateway, never()).callTool(eq(SHARED), anyString(), anyMap(), anyMap());
        verify(gateway, never()).callTool(eq(SEARCH), anyMap(), anyMap());
    }

    @Test
    void toolsThatDoNotCollideKeepTheirNames() {
        var service = service(List.of(tool(SHARED, SEARCH), tool(PERSON, "ask_oreilly_experts"),
                tool("workspace-mcp", "workspace_head")), List.of(), List.of());

        assertEquals(List.of("ask_oreilly_experts", SEARCH, "workspace_head"), modelNames(service));
        call(service, "workspace_head");
        verify(gateway).callTool(eq("workspace-mcp"), eq("workspace_head"), anyMap(), anyMap());
    }

    @Test
    void aBareNameSeveralServersOfferIsNotOfferedAndNoCallIsRouted() {
        var service = service(List.of(tool(SHARED, SEARCH), tool(PERSON, SEARCH)), List.of(SEARCH), List.of());

        assertEquals(List.of(), modelNames(service));
        assertEquals(Map.of(SEARCH, List.of(SHARED, PERSON)), service.ambiguousDeclarations());
        assertFalse(service.offeredDeclarations().contains(SEARCH));
        verify(gateway, never()).callTool(anyString(), anyString(), anyMap(), anyMap());
    }

    @Test
    void aBareNameOneServerOffersKeepsWorkingAndIsRoutedToThatServer() {
        var service = service(List.of(tool(SHARED, SEARCH), tool(PERSON, "ask_oreilly_experts")),
                List.of("ask_oreilly_experts"), List.of());

        assertEquals(List.of("ask_oreilly_experts"), modelNames(service));
        assertTrue(service.ambiguousDeclarations().isEmpty());
        call(service, "ask_oreilly_experts");
        verify(gateway).callTool(eq(PERSON), eq("ask_oreilly_experts"), anyMap(), anyMap());
    }

    @Test
    void aDeclaredServerAndToolAreOfferedUnderBothDeclaredForms() {
        var service = service(List.of(tool(SHARED, SEARCH), tool(PERSON, SEARCH)),
                List.of(PERSON + "/" + SEARCH), List.of());

        assertTrue(service.offeredDeclarations().contains(PERSON + "/" + SEARCH));
        assertFalse(service.offeredDeclarations().contains(SHARED + "/" + SEARCH));
    }

    @Test
    void aDisabledToolIsDroppedByServerOrByBareName() {
        var offered = List.of(tool(SHARED, SEARCH), tool(PERSON, SEARCH));

        assertEquals(List.of(SEARCH), modelNames(service(offered, List.of(), List.of(SHARED + "/" + SEARCH))));
        assertEquals(List.of(), modelNames(service(offered, List.of(), List.of(SEARCH))));
    }

    @Test
    void aGatewayThatNamesNoServerKeepsTheBareNameAndTheBareCall() {
        var service = service(List.of(new GatewayClient.ToolInfo("fetch", "does fetch", null)), List.of(), List.of());

        assertEquals(List.of("fetch"), modelNames(service));
        call(service, "fetch");
        verify(gateway).callTool(eq("fetch"), anyMap(), anyMap());
    }
}
