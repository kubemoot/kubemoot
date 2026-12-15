package kubemoot.ai.mcpgateway.service;

import io.modelcontextprotocol.spec.McpError;
import io.modelcontextprotocol.spec.McpSchema;
import kubemoot.ai.mcpgateway.model.ToolCall;
import kubemoot.ai.mcpgateway.model.ToolInfo;
import kubemoot.ai.mcpgateway.model.ToolReply;
import org.junit.jupiter.api.Test;
import org.mockito.ArgumentCaptor;
import reactor.core.publisher.Mono;

import java.util.List;
import java.util.Map;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertNull;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.ArgumentMatchers.anyString;
import static org.mockito.ArgumentMatchers.eq;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.never;
import static org.mockito.Mockito.verify;
import static org.mockito.Mockito.when;

/** What the MCP endpoint lists, and where a tool call goes. The protocol itself is the SDK's; see McpEndpointTest. */
class ToolRouterTest {

    private final McpClientManager manager = mock(McpClientManager.class);
    private final MetaToolsService meta = mock(MetaToolsService.class);

    private static McpSchema.CallToolRequest request(String name, Map<String, Object> arguments) {
        return new McpSchema.CallToolRequest(name, arguments, null);
    }

    private static int code(Throwable failure) {
        return ((McpError) failure).getJsonRpcError().code();
    }

    @Test
    void toolsListFillsMissingDescriptionAndSchemaAndAppendsMetaTools() {
        when(manager.getAllTools()).thenReturn(List.of(new ToolInfo("echo", null, null, "s1", "s1")));
        when(meta.getMetaTools()).thenReturn(List.of(new ToolInfo("search_tools", "find", Map.of("a", 1), "_meta", "_meta")));
        List<McpSchema.Tool> tools = new ToolRouter(manager, meta).listTools();
        assertEquals(2, tools.size());
        assertEquals("echo", tools.get(0).name());
        assertEquals("", tools.get(0).description());
        assertEquals(Map.of(), tools.get(0).inputSchema());
        assertEquals(Map.of("kubemoot.ai/server", "s1", "kubemoot.ai/tool", "echo"), tools.get(0).meta());
        assertEquals("search_tools", tools.get(1).name());
        assertEquals("find", tools.get(1).description());
        assertEquals(Map.of("a", 1), tools.get(1).inputSchema());
        assertNull(tools.get(1).meta());
    }

    @Test
    void aToolNoServerOffersIsNotFoundAndNothingIsForwarded() {
        when(manager.resolveTool(null, "ghost")).thenReturn(ToolResolution.notFound("ghost"));
        ToolRouter router = new ToolRouter(manager, null);
        Throwable failure = assertThrows(Exception.class,
            () -> router.callTool(request("ghost", Map.of()), CallerScope.unrestricted()).block());
        assertEquals(-32602, code(failure));
        verify(manager, never()).callTool(anyString(), any(), any());
    }

    @Test
    void aMetaToolIsAnsweredHereAndNeverForwarded() {
        when(meta.isMetaTool("search_tools")).thenReturn(true);
        when(meta.executeMetaTool(eq("search_tools"), eq(Map.of("query", "x")), any())).thenReturn("{\"count\":0}");
        McpSchema.CallToolResult reply = new ToolRouter(manager, meta)
            .callTool(request("search_tools", Map.of("query", "x")), CallerScope.unrestricted()).block();
        assertEquals("{\"count\":0}", ((McpSchema.TextContent) reply.content().get(0)).text());
        verify(manager, never()).callTool(anyString(), any(), any());
    }

    @Test
    void aNonMapArgumentsValueBecomesEmptyArguments() {
        when(manager.resolveTool(null, "t")).thenReturn(ToolResolution.found("s1", "t", "s1"));
        when(manager.callTool(anyString(), any(), any()))
            .thenReturn(Mono.just(ToolReply.of(McpSchema.CallToolResult.builder().addTextContent("ok").build())));
        new ToolRouter(manager, null).callTool(request("t", null), CallerScope.unrestricted()).block();
        var captor = ArgumentCaptor.forClass(ToolCall.class);
        verify(manager).callTool(anyString(), captor.capture(), any());
        assertEquals(Map.of(), captor.getValue().arguments());
        assertNull(captor.getValue().metaOrNull());
    }
}
