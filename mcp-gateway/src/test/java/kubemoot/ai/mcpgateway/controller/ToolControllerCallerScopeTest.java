package kubemoot.ai.mcpgateway.controller;

import com.fasterxml.jackson.databind.ObjectMapper;
import kubemoot.ai.mcpgateway.config.McpGatewayProperties;
import kubemoot.ai.mcpgateway.service.CallerScope;
import kubemoot.ai.mcpgateway.service.CallerScopes;
import kubemoot.ai.mcpgateway.service.McpClientManager;
import kubemoot.ai.mcpgateway.service.MetaToolsService;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;
import org.mockito.ArgumentCaptor;
import org.springframework.http.HttpHeaders;

import java.nio.file.Files;
import java.nio.file.Path;
import java.util.Map;

import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.ArgumentMatchers.eq;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.verify;
import static org.mockito.Mockito.when;

/** The REST route of a meta-tool reads the caller the same way the MCP route does. */
class ToolControllerCallerScopeTest {

    private static final String ONE = "system:serviceaccount:crew-a:agent-one";

    @TempDir
    Path dir;

    private final MetaToolsService meta = mock(MetaToolsService.class);

    private ToolController controller(boolean scoped) throws Exception {
        var props = new McpGatewayProperties();
        if (scoped) {
            Path list = dir.resolve("callers.json");
            Files.writeString(list, "{\"callers\":{\"" + ONE + "\":[{\"server\":\"wx\",\"tool\":\"forecast\"}]}}");
            props.getCallers().setHeader("x-kubemoot-caller");
            props.getCallers().setFile(list.toString());
        }
        when(meta.isMetaTool("search_tools")).thenReturn(true);
        when(meta.executeMetaTool(eq("search_tools"), any(), any())).thenReturn("{}");
        return new ToolController(mock(McpClientManager.class), meta, new CallerScopes(props, new ObjectMapper()));
    }

    private CallerScope scopeSeen(ToolController controller, HttpHeaders headers) {
        controller.callTool("search_tools", new ToolController.ToolCallRequest(Map.of("query", "q"), null, null), headers).block();
        var captor = ArgumentCaptor.forClass(CallerScope.class);
        verify(meta).executeMetaTool(eq("search_tools"), any(), captor.capture());
        return captor.getValue();
    }

    @Test
    void theCallerHeaderNamesTheScopeOfAMetaToolCall() throws Exception {
        var headers = new HttpHeaders();
        headers.add("x-kubemoot-caller", ONE);
        CallerScope scope = scopeSeen(controller(true), headers);
        assertTrue(scope.allows("wx", "forecast"));
        assertFalse(scope.allows("wx", "radar"));
    }

    @Test
    void aMetaToolCallWithNoHeaderSeesNothingWhenACallerHeaderIsConfigured() throws Exception {
        assertFalse(scopeSeen(controller(true), new HttpHeaders()).allows("wx", "forecast"));
    }

    @Test
    void aGatewayWithNoCallerHeaderConfiguredKeepsEveryToolForEveryCaller() throws Exception {
        assertTrue(scopeSeen(controller(false), new HttpHeaders()).isUnrestricted());
    }
}
