package kubemoot.ai.mcpgateway.service;

import com.fasterxml.jackson.databind.ObjectMapper;
import kubemoot.ai.mcpgateway.authz.CallerRegistry;
import kubemoot.ai.mcpgateway.authz.Refusal;
import kubemoot.ai.mcpgateway.authz.ToolCallAuthorizer;
import kubemoot.ai.mcpgateway.authz.ToolListPolicy;
import kubemoot.ai.mcpgateway.authz.WorkloadVerifier;
import kubemoot.ai.mcpgateway.model.McpMessage;
import kubemoot.ai.mcpgateway.model.ToolInfo;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import reactor.core.publisher.Mono;

import java.time.Duration;
import java.util.List;
import java.util.Map;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertNull;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.never;
import static org.mockito.Mockito.verify;
import static org.mockito.Mockito.when;

/** The MCP endpoint refuses tools/call and tools/list exactly as the tool port does, with the same authorizer. */
class ToolRouterAuthorizationTest {

    private static final Duration WAIT = Duration.ofSeconds(10);
    private static final String CREW_AUTH = "Bearer crew-token";
    private static final String SERVER = "srv";
    private static final String SEARCH = "search";
    private static final String REGISTRY = """
        {"callers":[{"namespace":"ns","serviceAccount":"pilot-agents","crew":"pilot",
          "agents":[{"enabledTools":["search"]}]}]}""";

    private final McpClientManager manager = mock(McpClientManager.class);
    private final CallerRegistry registry = new CallerRegistry();
    private ToolRouter router;

    @BeforeEach
    void wire() throws Exception {
        WorkloadVerifier verifier = token -> switch (token) {
            case "crew-token" -> new WorkloadVerifier.Identity("ns", "pilot-agents");
            case "stranger" -> new WorkloadVerifier.Identity("ns", "somebody-else");
            default -> throw new Refusal(401, "refused: the token is not valid for the audience kubemoot-mcp-gateway");
        };
        router = new ToolRouter(manager, null, new ToolCallAuthorizer(verifier, registry, new ToolListPolicy()));
        registry.replace(new ObjectMapper().readTree(REGISTRY));
        when(manager.resolveTool(any(), any())).thenAnswer(call -> new ToolResolution("id", call.getArgument(1), List.of(SERVER)));
        when(manager.forwardRequest(any(), any(McpMessage.class), any())).thenReturn(Mono.just(
            McpMessage.response(1, Map.of("content", List.of(Map.of("type", "text", "text", "done"))))));
        when(manager.getAllTools()).thenReturn(List.of(
            new ToolInfo(SEARCH, "d", Map.of(), "id", SERVER), new ToolInfo("delete", "d", Map.of(), "id", SERVER)));
    }

    private McpMessage call(String tool, String authorization) {
        return router.handleRequest(McpMessage.request(1, "tools/call", Map.of("name", tool, "arguments", Map.of())),
            authorization).block(WAIT);
    }

    private void assertRefused(McpMessage reply, int code, String mention) {
        assertEquals(code, reply.error().code());
        assertTrue(reply.error().message().startsWith("refused: "), reply.error().message());
        assertTrue(reply.error().message().contains(mention), reply.error().message());
        verify(manager, never()).forwardRequest(any(), any(McpMessage.class), any());
    }

    @Test
    void aToolsCallWithNoTokenIsRefused() {
        assertRefused(call(SEARCH, null), ToolRouter.ERROR_UNAUTHENTICATED, "no ServiceAccount token");
    }

    @Test
    void aToolsCallWithATokenOfAnotherAudienceIsRefused() {
        assertRefused(call(SEARCH, "Bearer an-api-server-token"), ToolRouter.ERROR_UNAUTHENTICATED, "audience");
    }

    @Test
    void aToolsCallFromAnUnregisteredAccountIsRefused() {
        assertRefused(call(SEARCH, "Bearer stranger"), ToolRouter.ERROR_FORBIDDEN, "not an agent of a crew");
    }

    @Test
    void aToolsCallOutsideTheListIsRefused() {
        assertRefused(call("delete", CREW_AUTH), ToolRouter.ERROR_FORBIDDEN, "tool delete of server srv is not enabled for crew pilot");
    }

    @Test
    void aToolsCallBeforeTheRegistryArrivedIsRefused() {
        router = new ToolRouter(manager, null, new ToolCallAuthorizer(token -> {
            throw new AssertionError("no token is checked without a registry");
        }, new CallerRegistry(), new ToolListPolicy()));
        assertRefused(call(SEARCH, CREW_AUTH), ToolRouter.ERROR_UNAVAILABLE, "no caller registry yet");
    }

    @Test
    void anAllowedCallerReachesTheTool() {
        var reply = call(SEARCH, CREW_AUTH);
        assertNull(reply.error());
    }

    @Test
    @SuppressWarnings("unchecked")
    void toolsListHoldsOnlyWhatTheCallerMayCallAndRefusesAnUnknownCaller() {
        var reply = router.handleRequest(McpMessage.request(2, "tools/list", Map.of()), CREW_AUTH).block(WAIT);
        var tools = (List<Map<String, Object>>) ((Map<String, Object>) reply.result()).get("tools");
        assertEquals(List.of(SEARCH), tools.stream().map(t -> t.get("name")).toList());

        var none = router.handleRequest(McpMessage.request(3, "tools/list", Map.of()), null).block(WAIT);
        assertEquals(ToolRouter.ERROR_UNAUTHENTICATED, none.error().code());
    }

    @Test
    void initializeNeedsNoToken() {
        assertNull(router.handleRequest(McpMessage.request(4, "initialize", Map.of()), null).block(WAIT).error());
    }
}
