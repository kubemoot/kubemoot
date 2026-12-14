package kubemoot.ai.mcpgateway.controller;

import com.fasterxml.jackson.databind.ObjectMapper;
import kubemoot.ai.mcpgateway.authz.CallerRegistry;
import kubemoot.ai.mcpgateway.authz.Refusal;
import kubemoot.ai.mcpgateway.authz.ToolCallAuthorizer;
import kubemoot.ai.mcpgateway.authz.ToolListPolicy;
import kubemoot.ai.mcpgateway.authz.WorkloadVerifier;
import kubemoot.ai.mcpgateway.controller.ToolController.ToolCallRequest;
import kubemoot.ai.mcpgateway.controller.ToolController.ToolCallResponse;
import kubemoot.ai.mcpgateway.model.McpMessage;
import kubemoot.ai.mcpgateway.model.ToolInfo;
import kubemoot.ai.mcpgateway.service.McpClientManager;
import kubemoot.ai.mcpgateway.service.MetaToolsService;
import kubemoot.ai.mcpgateway.service.ToolResolution;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import org.springframework.http.ResponseEntity;
import reactor.core.publisher.Mono;

import java.time.Duration;
import java.util.List;
import java.util.Map;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.never;
import static org.mockito.Mockito.verify;
import static org.mockito.Mockito.when;

/** The tool port refuses a call before it reaches a server, and makes it only for an agent whose crew lists the tool. */
class ToolControllerAuthorizationTest {

    private static final Duration WAIT = Duration.ofSeconds(10);
    private static final String SEARCH = "search";
    private static final String SERVER = "srv";
    private static final String CREW_AUTH = "Bearer crew-token";
    private static final String REGISTRY = """
        {"callers":[{"namespace":"ns","serviceAccount":"pilot-agents","crew":"pilot",
          "agents":[{"enabledTools":["search"]}]}]}""";

    private final McpClientManager manager = mock(McpClientManager.class);
    private final MetaToolsService meta = mock(MetaToolsService.class);
    private final CallerRegistry registry = new CallerRegistry();
    private ToolController controller;

    @BeforeEach
    void wire() throws Exception {
        WorkloadVerifier verifier = token -> {
            if (token.equals("crew-token")) {
                return new WorkloadVerifier.Identity("ns", "pilot-agents");
            }
            throw new Refusal(401, "refused: the token is not valid for the audience kubemoot-mcp-gateway");
        };
        controller = new ToolController(manager, meta, new ToolCallAuthorizer(verifier, registry, new ToolListPolicy()));
        registry.replace(new ObjectMapper().readTree(REGISTRY));
        when(manager.resolveTool(any(), any())).thenAnswer(call -> new ToolResolution("id-" + call.getArgument(1),
                call.getArgument(1), List.of(SERVER)));
        when(manager.forwardRequest(any(), any(McpMessage.class), any())).thenReturn(Mono.just(
            McpMessage.response(1, Map.of("content", List.of(Map.of("type", "text", "text", "done"))))));
    }

    private ResponseEntity<ToolCallResponse> call(String tool, String authorization) {
        return controller.callToolAuthorized(tool, new ToolCallRequest(Map.of("query", "x")), authorization).block(WAIT);
    }

    private void assertRefused(ResponseEntity<ToolCallResponse> reply, int status, String mention) {
        assertEquals(status, reply.getStatusCode().value());
        assertTrue(reply.getBody().isError());
        assertTrue(reply.getBody().content().startsWith("refused: "), reply.getBody().content());
        assertTrue(reply.getBody().content().contains(mention), reply.getBody().content());
        verify(manager, never()).forwardRequest(any(), any(McpMessage.class), any());
    }

    @Test
    void aCallWithNoTokenIsRefused401AndNoServerIsCalled() {
        assertRefused(call(SEARCH, null), 401, "no ServiceAccount token");
    }

    @Test
    void aTokenOfTheWrongAudienceIsRefused401() {
        assertRefused(call(SEARCH, "Bearer an-api-server-token"), 401, "audience kubemoot-mcp-gateway");
    }

    @Test
    void aValidTokenOfNoCrewAgentIsRefused403() throws Exception {
        registry.replace(new ObjectMapper().readTree("{\"callers\":[]}"));
        assertRefused(call(SEARCH, CREW_AUTH), 403, "not an agent of a crew this gateway serves");
    }

    @Test
    void aToolOutsideTheCrewsListIsRefused403() {
        assertRefused(call("delete", CREW_AUTH), 403, "tool delete of server srv is not enabled for crew pilot");
    }

    @Test
    void aGatewayWithNoRegistryYetRefusesWithAClearError() {
        controller = new ToolController(manager, meta, new ToolCallAuthorizer(token -> {
            throw new AssertionError("no token is checked before there is a registry to check it against");
        }, new CallerRegistry(), new ToolListPolicy()));
        assertRefused(call(SEARCH, CREW_AUTH), 503, "no caller registry yet");
    }

    @Test
    void aControllerBuiltWithoutAnAuthorizerRefusesEveryCall() {
        controller = new ToolController(manager, meta, null);
        assertRefused(call(SEARCH, CREW_AUTH), 503, "no call authorizer");
    }

    @Test
    void aToolInTheListIsCalledAndItsResultReturned() {
        var reply = call(SEARCH, CREW_AUTH);
        assertEquals(200, reply.getStatusCode().value());
        assertFalse(reply.getBody().isError());
        assertEquals("done", reply.getBody().content());
    }

    @Test
    void aToolTheServersDoNotOfferIsLeftToTheRouterToReport() {
        when(manager.resolveTool(any(), any())).thenReturn(new ToolResolution(null, "ghost", List.of()));
        var reply = call("ghost", CREW_AUTH);
        assertEquals(200, reply.getStatusCode().value());
        assertTrue(reply.getBody().isError());
        assertTrue(reply.getBody().content().startsWith("Tool not found"), reply.getBody().content());
    }

    @Test
    void aMetaToolNeedsAKnownCallerButNoListEntry() throws Exception {
        when(meta.isMetaTool("search_tools")).thenReturn(true);
        when(meta.executeMetaTool(any(), any())).thenReturn("found");
        assertEquals("found", call("search_tools", CREW_AUTH).getBody().content());
        assertRefused(call("search_tools", null), 401, "no ServiceAccount token");
    }

    @Test
    void anEditOfTheListReachesTheNextCallWithNoRestart() throws Exception {
        assertEquals(403, call("read", CREW_AUTH).getStatusCode().value());
        registry.replace(new ObjectMapper().readTree(REGISTRY.replace("[\"search\"]", "[\"search\",\"read\"]")));
        assertEquals(200, call("read", CREW_AUTH).getStatusCode().value());
    }

    // ---- listings reveal only what the caller may call ----------------------------------------

    private static ToolInfo tool(String name) {
        return new ToolInfo(name, "d", Map.of(), "id", SERVER);
    }

    private static List<String> names(ResponseEntity<Object> reply) {
        return ((ToolController.ToolListResponse) reply.getBody()).tools().stream().map(ToolInfo::name).toList();
    }

    @Test
    void theSharedListHoldsOnlyTheToolsTheCallerMayCall() {
        when(manager.getAllTools()).thenReturn(List.of(tool(SEARCH), tool("delete")));
        var reply = controller.listToolsAuthorized(CREW_AUTH).block(WAIT);
        assertEquals(200, reply.getStatusCode().value());
        assertEquals(List.of(SEARCH), names(reply));
    }

    @Test
    void aPersonsListHoldsOnlyTheToolsTheCallerMayCall() {
        when(manager.getToolsFor(any())).thenReturn(Mono.just(List.of(tool(SEARCH), tool("delete"))));
        var reply = controller.listToolsForCallerAuthorized(Map.of("conversationId", "c", "principalId", "p"), CREW_AUTH).block(WAIT);
        assertEquals(List.of(SEARCH), names(reply));
    }

    @Test
    void aListingWithNoTokenAnUnknownAccountOrNoRegistryIsRefused() throws Exception {
        for (String listing : List.of("shared", "person")) {
            assertEquals(401, listing(listing, null).getStatusCode().value(), listing);
            assertEquals(401, listing(listing, "Bearer an-api-server-token").getStatusCode().value(), listing);
        }
        registry.replace(new ObjectMapper().readTree("{\"callers\":[]}"));
        assertEquals(403, listing("shared", CREW_AUTH).getStatusCode().value());
        controller = new ToolController(manager, meta, new ToolCallAuthorizer(token -> {
            throw new AssertionError("nothing is checked without a registry");
        }, new CallerRegistry(), new ToolListPolicy()));
        assertEquals(503, listing("person", CREW_AUTH).getStatusCode().value());
        verify(manager, never()).getAllTools();
    }

    private ResponseEntity<Object> listing(String which, String authorization) {
        return ("shared".equals(which)
            ? controller.listToolsAuthorized(authorization)
            : controller.listToolsForCallerAuthorized(Map.of("conversationId", "c", "principalId", "p"), authorization))
            .block(WAIT);
    }
}
