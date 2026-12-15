package kubemoot.ai.mcpgateway.service;

import io.modelcontextprotocol.spec.McpSchema;
import kubemoot.ai.mcpgateway.model.ToolInfo;
import org.junit.jupiter.api.Test;

import java.util.List;
import java.util.Map;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertNull;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.when;

/** The MCP tool list tells a client which server offers each tool, under what name, whatever name it is listed by. */
class ToolRouterListMetaTest {

    private final McpClientManager manager = mock(McpClientManager.class);

    private List<McpSchema.Tool> listed(MetaToolsService meta) {
        return new ToolRouter(manager, meta).listTools();
    }

    private static ToolInfo tool(String server, String name, Map<String, Object> annotations) {
        return new ToolInfo(name, "d", Map.of("type", "object"), server + "-id", server, annotations);
    }

    @Test
    void eachToolNamesItsServerAndItsOwnNameEvenWhenListedUnderAPrefixedName() {
        when(manager.getAllTools()).thenReturn(List.of(tool("a", "echo", null), tool("b", "echo", null), tool("b", "ping", null)));
        var tools = listed(null);
        assertEquals("a__echo", tools.get(0).name());
        assertEquals(Map.of("kubemoot.ai/server", "a", "kubemoot.ai/tool", "echo"), tools.get(0).meta());
        assertEquals("b__echo", tools.get(1).name());
        assertEquals("echo", tools.get(1).meta().get("kubemoot.ai/tool"));
        assertEquals("ping", tools.get(2).name());
        assertEquals("b", tools.get(2).meta().get("kubemoot.ai/server"));
    }

    @Test
    void annotationsAndThePerPersonMarkArePassedOn() {
        var annotated = tool("a", "read", Map.of("readOnlyHint", true)).asPerPerson();
        when(manager.getAllTools()).thenReturn(List.of(annotated));
        var entry = listed(null).get(0);
        assertEquals(Map.of("readOnlyHint", true), Map.of("readOnlyHint", entry.annotations().readOnlyHint()));
        assertEquals(true, entry.meta().get("kubemoot.ai/perPerson"));
    }

    @Test
    void theGatewaysOwnToolsHaveNoServer() {
        when(manager.getAllTools()).thenReturn(List.of());
        var meta = mock(MetaToolsService.class);
        when(meta.getMetaTools()).thenReturn(List.of(new ToolInfo("search_tools", "s", Map.of(), "_meta", "_meta")));
        var tools = listed(meta);
        assertEquals("search_tools", tools.get(0).name());
        assertNull(tools.get(0).meta());
    }
}
