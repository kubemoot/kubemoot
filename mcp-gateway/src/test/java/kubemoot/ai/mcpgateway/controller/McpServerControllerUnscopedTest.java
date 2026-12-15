package kubemoot.ai.mcpgateway.controller;

import io.modelcontextprotocol.client.McpSyncClient;
import io.modelcontextprotocol.spec.McpSchema;
import kubemoot.ai.mcpgateway.mcpserver.McpEndpointFixture;
import kubemoot.ai.mcpgateway.service.CallerScope;
import kubemoot.ai.mcpgateway.service.McpClientManager;
import kubemoot.ai.mcpgateway.service.ToolRouter;
import org.junit.jupiter.api.AfterAll;
import org.junit.jupiter.api.Test;
import org.mockito.ArgumentCaptor;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.boot.test.context.SpringBootTest;
import org.springframework.test.context.TestPropertySource;
import org.springframework.test.context.bean.override.mockito.MockitoSpyBean;

import java.io.IOException;
import java.util.Map;

import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.Mockito.verify;

/** With no caller header configured, a client's header changes nothing: the endpoint serves every caller the same. */
@SpringBootTest(webEnvironment = SpringBootTest.WebEnvironment.RANDOM_PORT)
@TestPropertySource(properties = "mcp.gateway.callers.header=")
class McpServerControllerUnscopedTest {

    private static final McpEndpointFixture.Backend BACKEND = startBackend();

    @Value("${local.server.port}")
    private int port;

    @Autowired
    private McpClientManager manager;

    @MockitoSpyBean
    private ToolRouter router;

    private static McpEndpointFixture.Backend startBackend() {
        try {
            return new McpEndpointFixture.Backend();
        } catch (IOException e) {
            throw new IllegalStateException(e);
        }
    }

    @AfterAll
    static void stopBackend() {
        BACKEND.stop();
    }

    @Test
    void theCallerHeaderIsIgnoredWhenNoneIsConfigured() throws Exception {
        manager.registerServer("wx", BACKEND.url(), "http");
        long deadline = System.nanoTime() + 20_000_000_000L;
        boolean listed = false;
        while (!listed && System.nanoTime() < deadline) {
            try (McpSyncClient probe = McpEndpointFixture.streamable(port, null)) {
                probe.initialize();
                listed = probe.listTools().tools().size() == 2;
            } catch (RuntimeException e) {
                Thread.sleep(100);
            }
        }
        assertTrue(listed, "the tools are on the endpoint");
        try (McpSyncClient client = McpEndpointFixture.streamable(port, "system:serviceaccount:crew-a:someone")) {
            client.initialize();
            client.callTool(new McpSchema.CallToolRequest("forecast", Map.of()));
        }

        var scope = ArgumentCaptor.forClass(CallerScope.class);
        verify(router).callTool(any(), scope.capture());
        assertTrue(scope.getValue().isUnrestricted(), "a client's header must not narrow or widen anything");
    }
}
