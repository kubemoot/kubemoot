package kubemoot.ai.mcpgateway.service;

import io.modelcontextprotocol.spec.McpSchema;
import kubemoot.ai.mcpgateway.model.ToolCall;
import kubemoot.ai.mcpgateway.model.ToolReply;
import org.junit.jupiter.api.Test;
import org.mockito.ArgumentCaptor;
import reactor.core.publisher.Mono;

import java.util.LinkedHashMap;
import java.util.Map;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertNull;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.ArgumentMatchers.eq;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.verify;
import static org.mockito.Mockito.when;

/** The MCP endpoint forwards only the requester keys of a caller's {@code _meta}. */
class ToolRouterMetaTest {

    private final McpClientManager manager = mock(McpClientManager.class);
    private final ToolRouter router = new ToolRouter(manager, null);

    private ToolCall forwardedFor(Object meta) {
        when(manager.resolveTool(null, "t")).thenReturn(ToolResolution.found("s1", "t", "s1"));
        when(manager.callTool(any(), any(), any())).thenReturn(Mono.just(ToolReply.of(
            McpSchema.CallToolResult.builder().addTextContent("ok").build())));
        router.callTool(new McpSchema.CallToolRequest("t", Map.of(), asMeta(meta)), CallerScope.unrestricted()).block();
        var captor = ArgumentCaptor.forClass(ToolCall.class);
        verify(manager).callTool(eq("s1"), captor.capture(), any());
        return captor.getValue();
    }

    /** The request's meta as a client sends it: a map, or (to be dropped) anything else. */
    private static Map<String, Object> asMeta(Object meta) {
        @SuppressWarnings("unchecked")
        Map<String, Object> map = meta instanceof Map<?, ?> m ? (Map<String, Object>) m : null;
        return map;
    }

    @Test
    void forgedKeysAndInvalidValuesAreDropped() {
        var meta = new LinkedHashMap<String, Object>();
        meta.put("timeZone", "Europe/Paris");
        meta.put("localDateTime", "not a date");
        meta.put("secret", "x");
        assertEquals(Map.of("timeZone", "Europe/Paris"), forwardedFor(meta).metaOrNull());
    }

    @Test
    void aNonMapMetaIsDropped() {
        assertNull(forwardedFor("oops").metaOrNull());
    }
}
