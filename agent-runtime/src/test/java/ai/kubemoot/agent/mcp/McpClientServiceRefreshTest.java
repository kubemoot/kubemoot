package ai.kubemoot.agent.mcp;

import ai.kubemoot.agent.config.AgentProperties;
import ai.kubemoot.agent.gateway.GatewayClient;
import ai.kubemoot.agent.util.Stopwatch;
import com.fasterxml.jackson.databind.ObjectMapper;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;

import java.util.List;
import java.util.Optional;
import java.util.Set;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.atomic.AtomicInteger;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.times;
import static org.mockito.Mockito.verify;
import static org.mockito.Mockito.when;

/**
 * The gateway tool list is re-read when it is empty or stale, so a tool server that
 * registers after the agent started is used without restarting the agent. The times the tests pass
 * in come from the same monotonic clock the service stamps its reads with, so a wall-clock step
 * between the two cannot move a read across its time to live.
 */
class McpClientServiceRefreshTest {

    private GatewayClient gateway;
    private McpClientService service;

    private static GatewayClient.ToolInfo tool(String name) {
        return new GatewayClient.ToolInfo(name, "does " + name, null);
    }

    private static List<String> names(McpClientService s) {
        return s.listTools().stream().map(McpClientService.ToolInfo::name).sorted().toList();
    }

    @BeforeEach
    void setUp() {
        var props = mock(AgentProperties.class);
        var gatewayProps = mock(AgentProperties.Gateway.class);
        when(props.gateway()).thenReturn(gatewayProps);
        when(gatewayProps.enabled()).thenReturn(true);
        when(gatewayProps.endpoint()).thenReturn(Optional.of("http://gateway:8080"));
        when(props.mcpServers()).thenReturn(Optional.empty());
        when(props.enabledTools()).thenReturn(Optional.empty());
        when(props.disabledTools()).thenReturn(Optional.empty());

        gateway = mock(GatewayClient.class);
        when(gateway.isConfigured()).thenReturn(true);
        service = new McpClientService(props);
        service.gatewayClient = gateway;
    }

    @Test
    void anEmptyListIsReadAgainAndPicksUpALateServer() {
        when(gateway.listTools()).thenReturn(List.of());
        service.initialize();
        assertEquals(List.of(), names(service));

        when(gateway.listTools()).thenReturn(List.of(tool("fetch")));
        var soon = Stopwatch.monotonicNow();
        assertFalse(service.refreshGatewayToolsIfStale(soon), "an empty list is not re-read on every turn");
        verify(gateway, times(1)).listTools();

        var afterRetry = soon.plus(McpClientService.EMPTY_TOOL_LIST_RETRY).plusSeconds(1);
        assertTrue(service.refreshGatewayToolsIfStale(afterRetry));
        assertEquals(List.of("fetch"), names(service));
    }

    @Test
    void aFreshListIsNotReadAgainBeforeItsTimeToLive() {
        when(gateway.listTools()).thenReturn(List.of(tool("fetch")));
        service.initialize();

        assertFalse(service.refreshGatewayToolsIfStale(Stopwatch.monotonicNow()));
        verify(gateway, times(1)).listTools();
    }

    @Test
    void aStaleListFollowsAddedAndRemovedTools() {
        when(gateway.listTools()).thenReturn(List.of(tool("fetch"), tool("search")));
        service.initialize();

        when(gateway.listTools()).thenReturn(List.of(tool("fetch"), tool("pods_list")));
        var later = Stopwatch.monotonicNow().plus(McpClientService.TOOL_LIST_TTL).plusSeconds(1);
        assertTrue(service.refreshGatewayToolsIfStale(later));
        assertEquals(List.of("fetch", "pods_list"), names(service));
    }

    @Test
    void anUnchangedStaleListReportsNoChange() {
        when(gateway.listTools()).thenReturn(List.of(tool("fetch")));
        service.initialize();

        var later = Stopwatch.monotonicNow().plus(McpClientService.TOOL_LIST_TTL).plusSeconds(1);
        assertFalse(service.refreshGatewayToolsIfStale(later));
        verify(gateway, times(2)).listTools();
    }

    @Test
    void anEmptyOrFailedReadKeepsTheKnownTools() {
        when(gateway.listTools()).thenReturn(List.of(tool("fetch")));
        service.initialize();
        var later = Stopwatch.monotonicNow().plus(McpClientService.TOOL_LIST_TTL).plusSeconds(1);

        when(gateway.listTools()).thenReturn(List.of());
        assertFalse(service.refreshGatewayToolsIfStale(later));
        assertEquals(List.of("fetch"), names(service));

        when(gateway.listTools()).thenThrow(new IllegalStateException("gateway down"));
        assertFalse(service.refreshGatewayToolsIfStale(later.plus(McpClientService.TOOL_LIST_TTL).plusSeconds(1)));
        assertEquals(List.of("fetch"), names(service));
    }

    @Test
    void nothingIsReadWhenTheGatewayIsNotConfigured() {
        when(gateway.listTools()).thenReturn(List.of());
        service.initialize();
        when(gateway.isConfigured()).thenReturn(false);

        assertFalse(service.refreshGatewayToolsIfStale(Stopwatch.monotonicNow().plus(McpClientService.TOOL_LIST_TTL).plusSeconds(1)));
        verify(gateway, times(1)).listTools();
    }

    private static GatewayClient.ToolInfo toolWithSchema(String name, String schemaJson) throws Exception {
        return new GatewayClient.ToolInfo(name, "does " + name, new ObjectMapper().readTree(schemaJson));
    }

    private static Object schemaOf(McpClientService s, String name) {
        return s.listTools().stream().filter(t -> t.name().equals(name)).findFirst().orElseThrow().inputSchema();
    }

    @Test
    void aStaleListFollowsAChangedInputSchemaOfAKeptTool() throws Exception {
        var before = toolWithSchema("helm_list", "{\"type\":\"object\",\"properties\":{\"namespace\":{}}}");
        var after = toolWithSchema("helm_list",
                "{\"type\":\"object\",\"properties\":{\"namespace\":{},\"all_namespaces\":{}}}");
        when(gateway.listTools()).thenReturn(List.of(before));
        service.initialize();

        when(gateway.listTools()).thenReturn(List.of(after));
        var later = Stopwatch.monotonicNow().plus(McpClientService.TOOL_LIST_TTL).plusSeconds(1);
        assertTrue(service.refreshGatewayToolsIfStale(later), "a server restarted with a new schema is picked up");
        assertEquals(after.inputSchema(), schemaOf(service, "helm_list"));
    }

    @Test
    void anIdenticalStaleListWithSchemasReportsNoChange() throws Exception {
        var schema = "{\"type\":\"object\",\"properties\":{\"namespace\":{}}}";
        when(gateway.listTools()).thenReturn(List.of(toolWithSchema("helm_list", schema)));
        service.initialize();

        when(gateway.listTools()).thenReturn(List.of(toolWithSchema("helm_list", schema)));
        var later = Stopwatch.monotonicNow().plus(McpClientService.TOOL_LIST_TTL).plusSeconds(1);
        assertFalse(service.refreshGatewayToolsIfStale(later), "an equal schema read again is not a change");
    }

    @Test
    void aReloadReadsAListThatFailedMomentsAgo() {
        when(gateway.listTools()).thenReturn(List.of());
        when(gateway.lastListError()).thenReturn(Optional.of("gateway answered HTTP 503"));
        service.initialize();

        when(gateway.listTools()).thenReturn(List.of(tool("fetch")));
        assertFalse(service.refreshGatewayToolsIfStale(Stopwatch.monotonicNow()), "the age rule alone would wait");
        assertTrue(service.reloadGatewayTools());
        assertEquals(List.of("fetch"), names(service));
    }

    @Test
    void aReloadCompletesAFreshListThatCameBackShort() {
        when(gateway.listTools()).thenReturn(List.of(tool("fetch")));
        service.initialize();

        when(gateway.listTools()).thenReturn(List.of(tool("fetch"), tool("pods_list")));
        assertTrue(service.reloadGatewayTools());
        assertEquals(List.of("fetch", "pods_list"), names(service));
    }

    @Test
    void aReloadFromAGatewayThatIsNeverReadyChangesNothing() {
        when(gateway.listTools()).thenReturn(List.of());
        service.initialize();

        assertFalse(service.reloadGatewayTools());
        when(gateway.listTools()).thenThrow(new IllegalStateException("gateway down"));
        assertFalse(service.reloadGatewayTools());
        assertEquals(List.of(), names(service));
    }

    @Test
    void aReloadReadsNothingWithoutAConfiguredGateway() {
        when(gateway.listTools()).thenReturn(List.of());
        service.initialize();
        when(gateway.isConfigured()).thenReturn(false);

        assertFalse(service.reloadGatewayTools());
        verify(gateway, times(1)).listTools();
    }

    @Test
    void aReaderSeesOneWholeListWhileAnotherReplacesIt() throws Exception {
        var first = List.of(tool("fetch"), tool("search"));
        var second = List.of(tool("pods_list"), tool("pods_log"));
        when(gateway.listTools()).thenReturn(first);
        service.initialize();
        var turn = new AtomicInteger();
        when(gateway.listTools()).thenAnswer(call -> turn.incrementAndGet() % 2 == 0 ? first : second);

        var writer = CompletableFuture.runAsync(() -> {
            for (int i = 0; i < 2_000; i++) {
                service.reloadGatewayTools();
            }
        });
        var whole = Set.of(List.of("fetch", "search"), List.of("pods_list", "pods_log"));
        while (!writer.isDone()) {
            var seen = names(service);
            assertTrue(whole.contains(seen), seen.toString());
        }
        writer.get();
    }
}
