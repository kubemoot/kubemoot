package kubemoot.ai.mcpgateway.mcpserver;

import io.modelcontextprotocol.spec.McpSchema;
import kubemoot.ai.mcpgateway.service.Caller;
import kubemoot.ai.mcpgateway.service.CallerScope;
import kubemoot.ai.mcpgateway.service.ToolCallRules;
import org.junit.jupiter.api.Test;

import java.util.Map;
import java.util.Set;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

/** The gateway's own tools: every agent's, and a calling server's only when it names them. */
class MetaToolVisibilityTest {

    private static final McpSchema.Tool SEARCH = McpSchema.Tool.builder()
            .name("search_tools").inputSchema(Map.of()).build();

    private static Caller caller(Set<String> metaTools) {
        return new Caller("system:serviceaccount:ns:a", CallerScope.none(), Set.of(), false, metaTools);
    }

    @Test
    void anAgentSeesAndMayCallThem() {
        assertTrue(McpServerConfig.visibleTo(caller(null), SEARCH));
        assertTrue(ToolCallRules.metaRefusal(caller(null), "search_tools").isEmpty());
    }

    @Test
    void aCallingServerHasOnlyThoseItNames() {
        assertFalse(McpServerConfig.visibleTo(caller(Set.of()), SEARCH));
        assertFalse(McpServerConfig.visibleTo(caller(Set.of("load_tools")), SEARCH));
        assertTrue(McpServerConfig.visibleTo(caller(Set.of("search_tools")), SEARCH));
        assertTrue(ToolCallRules.metaRefusal(caller(Set.of()), "search_tools").orElseThrow().contains("spec.callsTools"));
        assertEquals(java.util.Optional.empty(), ToolCallRules.metaRefusal(caller(Set.of("search_tools")), "search_tools"));
    }

    @Test
    void nobodyHasNone() {
        assertFalse(McpServerConfig.visibleTo(Caller.nobody(), SEARCH));
    }
}
