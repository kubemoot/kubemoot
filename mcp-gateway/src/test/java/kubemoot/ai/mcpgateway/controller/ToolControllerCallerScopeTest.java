package kubemoot.ai.mcpgateway.controller;

import kubemoot.ai.mcpgateway.authz.Refusal;
import kubemoot.ai.mcpgateway.model.ToolInfo;
import kubemoot.ai.mcpgateway.service.Caller;
import kubemoot.ai.mcpgateway.service.CallerScope;
import kubemoot.ai.mcpgateway.service.McpClientManager;
import kubemoot.ai.mcpgateway.service.MetaToolsService;
import kubemoot.ai.mcpgateway.service.TestCallers;
import kubemoot.ai.mcpgateway.service.ToolResolution;
import org.junit.jupiter.api.Test;
import org.mockito.ArgumentCaptor;
import org.springframework.http.HttpHeaders;

import java.util.List;
import java.util.Map;
import java.util.Set;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.ArgumentMatchers.anyString;
import static org.mockito.ArgumentMatchers.eq;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.never;
import static org.mockito.Mockito.verify;
import static org.mockito.Mockito.when;

/** The REST routes hold a caller to its tool list and its discussion folders. */
class ToolControllerCallerScopeTest {

    private static final String SERVER = "wx";
    private static final String SERVER_ID = "wx-id";
    private static final String ALLOWED = "forecast";
    private static final String OTHER = "radar";
    private static final CallerScope ONLY_FORECAST = (server, tool) -> SERVER.equals(server) && ALLOWED.equals(tool);
    private static final Caller AGENT = new Caller("system:serviceaccount:crew-a:agent-one", ONLY_FORECAST,
            Set.of(TestCallers.FOLDER), false);

    private final McpClientManager manager = mock(McpClientManager.class);
    private final MetaToolsService meta = mock(MetaToolsService.class);
    private final ToolController controller = new ToolController(manager, meta);

    private ToolController.ToolCallResponse call(String tool, Caller caller, Map<String, Object> requestMeta) {
        return controller.callTool(tool, new ToolController.ToolCallRequest(Map.of(), requestMeta, null),
                new HttpHeaders(), caller).block();
    }

    private void offers(String tool, boolean workspace) {
        when(manager.resolveTool(any(), eq(tool)))
                .thenReturn(new ToolResolution(SERVER_ID, tool, List.of(SERVER)));
        when(manager.usesWorkspace(SERVER_ID)).thenReturn(workspace);
    }

    private Refusal refused(String tool, Caller caller, Map<String, Object> requestMeta) {
        Refusal refusal = assertThrows(Refusal.class, () -> call(tool, caller, requestMeta));
        assertEquals(403, refusal.status());
        verify(manager, never()).callTool(anyString(), any(), any());
        return refusal;
    }

    @Test
    void aMetaToolCallIsScopedToTheCaller() {
        when(meta.isMetaTool("search_tools")).thenReturn(true);
        when(meta.executeMetaTool(eq("search_tools"), any(), any())).thenReturn("{}");

        call("search_tools", AGENT, null);

        var scope = ArgumentCaptor.forClass(CallerScope.class);
        verify(meta).executeMetaTool(eq("search_tools"), any(), scope.capture());
        assertTrue(scope.getValue() == ONLY_FORECAST);
    }

    @Test
    void aDirectCallOfAToolOutsideTheListIsRefusedAndReachesNoServer() {
        offers(OTHER, false);

        assertTrue(refused(OTHER, AGENT, null).getMessage().contains("not in the tool list"));
    }

    @Test
    void aWorkspaceToolNeedsTheCallersOwnFolder() {
        offers(ALLOWED, true);

        assertTrue(refused(ALLOWED, AGENT, null).getMessage().contains("workspacePrefix"));
        assertTrue(refused(ALLOWED, AGENT, Map.of("workspacePrefix", "crew-b/crew/thread-1/")).getMessage()
                .contains("another namespace or crew"));
        refused(ALLOWED, AGENT, Map.of("workspacePrefix", "crew-a/other/thread-1/"));
    }

    @Test
    void anotherCrewsFolderIsRefusedForAnyTool() {
        offers(ALLOWED, false);

        refused(ALLOWED, AGENT, Map.of("workspacePrefix", "crew-b/crew/thread-1/"));
    }

    @Test
    void theToolListsHoldOnlyTheCallersTools() {
        var all = List.of(new ToolInfo(ALLOWED, "", Map.of(), SERVER_ID, SERVER),
                new ToolInfo(OTHER, "", Map.of(), SERVER_ID, SERVER));
        when(manager.getAllTools()).thenReturn(all);
        when(manager.getToolsFor(any())).thenReturn(reactor.core.publisher.Mono.just(all));

        var shared = new ToolController(manager, null).listTools(AGENT);
        var person = controller.listToolsForCaller(Map.of("conversationId", "c1", "principalId", "p1"), AGENT).block();

        assertEquals(List.of(ALLOWED), shared.tools().stream().map(ToolInfo::name).toList());
        assertEquals(List.of(ALLOWED), person.tools().stream().map(ToolInfo::name).toList());
    }

    @Test
    void aCallingServerHasOnlyTheGatewayToolsItNames() {
        when(meta.isMetaTool("search_tools")).thenReturn(true);
        when(meta.getMetaTools()).thenReturn(List.of(new ToolInfo("search_tools", "", Map.of(), "_meta", "_meta")));
        when(manager.getAllTools()).thenReturn(List.of());
        var server = new Caller("system:serviceaccount:crew-a:srv", ONLY_FORECAST, Set.of(), false, Set.of());

        assertTrue(refused("search_tools", server, null).getMessage().contains("spec.callsTools"));
        verify(meta, never()).executeMetaTool(anyString(), any(), any());
        assertTrue(controller.listTools(server).tools().isEmpty());
        assertEquals(1, controller.listTools(AGENT).tools().size());
    }
}
