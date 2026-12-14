package kubemoot.ai.mcpgateway.service;

import kubemoot.ai.mcpgateway.model.McpMessage;
import kubemoot.ai.mcpgateway.model.ToolInfo;
import org.junit.jupiter.api.Test;

import java.util.List;
import java.util.Map;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.when;

/** The MCP tool list tells a client which server offers each tool, under what name, whatever name it is listed by. */
class ToolRouterListMetaTest {

    private final McpClientManager manager = mock(McpClientManager.class);

    @SuppressWarnings("unchecked")
    private List<Map<String, Object>> listed(MetaToolsService meta) {
        var reply = new ToolRouter(manager, meta).handleRequest(McpMessage.request(1, "tools/list", Map.of())).block();
        return (List<Map<String, Object>>) ((Map<String, Object>) reply.result()).get("tools");
    }

    private static ToolInfo tool(String server, String name, Map<String, Object> annotations) {
        return new ToolInfo(name, "d", Map.of("type", "object"), server + "-id", server, annotations);
    }

    @Test
    void eachToolNamesItsServerAndItsOwnNameEvenWhenListedUnderAPrefixedName() {
        when(manager.getAllTools()).thenReturn(List.of(tool("a", "echo", null), tool("b", "echo", null), tool("b", "ping", null)));
        var tools = listed(null);
        assertEquals("a__echo", tools.get(0).get("name"));
        assertEquals(Map.of("kubemoot.ai/server", "a", "kubemoot.ai/tool", "echo"), tools.get(0).get("_meta"));
        assertEquals("b__echo", tools.get(1).get("name"));
        assertEquals("echo", ((Map<?, ?>) tools.get(1).get("_meta")).get("kubemoot.ai/tool"));
        assertEquals("ping", tools.get(2).get("name"));
        assertEquals("b", ((Map<?, ?>) tools.get(2).get("_meta")).get("kubemoot.ai/server"));
    }

    @Test
    void annotationsAndThePerPersonMarkArePassedOn() {
        var annotated = tool("a", "read", Map.of("readOnlyHint", true)).asPerPerson();
        when(manager.getAllTools()).thenReturn(List.of(annotated));
        var entry = listed(null).get(0);
        assertEquals(Map.of("readOnlyHint", true), entry.get("annotations"));
        assertEquals(true, ((Map<?, ?>) entry.get("_meta")).get("kubemoot.ai/perPerson"));
    }

    @Test
    void theGatewaysOwnToolsHaveNoServer() {
        when(manager.getAllTools()).thenReturn(List.of());
        var meta = mock(MetaToolsService.class);
        when(meta.getMetaTools()).thenReturn(List.of(new ToolInfo("search_tools", "s", Map.of(), "_meta", "_meta")));
        var tools = listed(meta);
        assertEquals("search_tools", tools.get(0).get("name"));
        assertFalse(tools.get(0).containsKey("_meta"));
    }
}
