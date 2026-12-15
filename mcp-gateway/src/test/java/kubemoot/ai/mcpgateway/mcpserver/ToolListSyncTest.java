package kubemoot.ai.mcpgateway.mcpserver;

import io.modelcontextprotocol.server.McpAsyncServer;
import io.modelcontextprotocol.server.McpServerFeatures;
import io.modelcontextprotocol.spec.McpSchema;
import org.junit.jupiter.api.Test;
import org.mockito.ArgumentCaptor;
import reactor.core.publisher.Mono;

import java.util.ArrayList;
import java.util.List;
import java.util.Map;
import java.util.concurrent.atomic.AtomicReference;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.ArgumentMatchers.anyString;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.never;
import static org.mockito.Mockito.times;
import static org.mockito.Mockito.verify;
import static org.mockito.Mockito.when;

/** The tools the SDK server offers follow the gateway's tools, and a failed change is tried again. */
class ToolListSyncTest {

    private static final String FORECAST = "forecast";
    private static final String RADAR = "radar";

    private final McpAsyncServer server = mock(McpAsyncServer.class);
    private final AtomicReference<List<McpSchema.Tool>> current = new AtomicReference<>(List.of());
    private final ToolListSync sync = new ToolListSync(server, current::get, (exchange, request) -> Mono.empty());

    ToolListSyncTest() {
        when(server.addTool(any())).thenReturn(Mono.empty());
        when(server.removeTool(anyString())).thenReturn(Mono.empty());
    }

    private static McpSchema.Tool tool(String name, String description) {
        return McpSchema.Tool.builder().name(name).description(description).inputSchema(Map.of()).build();
    }

    private List<String> addedNames() {
        var added = ArgumentCaptor.forClass(McpServerFeatures.AsyncToolSpecification.class);
        verify(server, org.mockito.Mockito.atLeast(0)).addTool(added.capture());
        return added.getAllValues().stream().map(spec -> spec.tool().name()).toList();
    }

    @Test
    void theToolsTheGatewayHoldsAreAddedAndAnUnchangedListAddsNothingMore() {
        current.set(List.of(tool(FORECAST, "a"), tool(RADAR, "b")));
        sync.sync();
        sync.sync();

        assertEquals(List.of(FORECAST, RADAR), addedNames());
        verify(server, never()).removeTool(anyString());
    }

    @Test
    void aToolWhoseServerWasRemovedIsDroppedFromTheEndpoint() {
        current.set(List.of(tool(FORECAST, "a"), tool(RADAR, "b")));
        sync.sync();

        current.set(List.of(tool(RADAR, "b")));
        sync.sync();

        verify(server).removeTool(FORECAST);
        verify(server, never()).removeTool(RADAR);
    }

    @Test
    void aChangedDescriptionReplacesTheTool() {
        current.set(List.of(tool(FORECAST, "old")));
        sync.sync();

        current.set(List.of(tool(FORECAST, "new")));
        sync.sync();

        verify(server).removeTool(FORECAST);
        var added = ArgumentCaptor.forClass(McpServerFeatures.AsyncToolSpecification.class);
        verify(server, times(2)).addTool(added.capture());
        assertEquals("new", added.getAllValues().get(1).tool().description());
    }

    @Test
    void anAddThatFailedIsNotRecordedAndIsTriedAgainAtTheNextSync() {
        when(server.addTool(any())).thenReturn(Mono.error(new IllegalStateException("refused")), Mono.empty());
        current.set(List.of(tool(FORECAST, "a")));

        sync.sync();
        sync.sync();
        sync.sync();

        assertEquals(List.of(FORECAST, FORECAST), addedNames(), "tried twice, then recorded");
    }

    @Test
    void aRemoveThatFailedIsTriedAgainAtTheNextSync() {
        current.set(List.of(tool(FORECAST, "a")));
        sync.sync();
        when(server.removeTool(FORECAST)).thenReturn(Mono.error(new IllegalStateException("refused")), Mono.empty());

        current.set(List.of());
        sync.sync();
        sync.sync();
        sync.sync();

        verify(server, times(2)).removeTool(FORECAST);
    }

    @Test
    void aReplacementWhoseRemoveFailedKeepsTheOldToolRecordedAndRetriesTheWholeReplacement() {
        current.set(List.of(tool(FORECAST, "old")));
        sync.sync();
        when(server.removeTool(FORECAST)).thenReturn(Mono.error(new IllegalStateException("refused")), Mono.empty());

        current.set(List.of(tool(FORECAST, "new")));
        sync.sync();
        sync.sync();

        verify(server, times(2)).removeTool(FORECAST);
        var added = ArgumentCaptor.forClass(McpServerFeatures.AsyncToolSpecification.class);
        verify(server, times(2)).addTool(added.capture());
        assertEquals("new", added.getAllValues().get(1).tool().description());
    }

    @Test
    void aReplacementWhoseAddFailedAfterTheRemoveAddsTheNewToolAtTheNextSync() {
        current.set(List.of(tool(FORECAST, "old")));
        sync.sync();
        when(server.addTool(any())).thenReturn(Mono.error(new IllegalStateException("refused")), Mono.empty());

        current.set(List.of(tool(FORECAST, "new")));
        sync.sync();
        sync.sync();

        verify(server, times(1)).removeTool(FORECAST);
        List<String> descriptions = new ArrayList<>();
        var added = ArgumentCaptor.forClass(McpServerFeatures.AsyncToolSpecification.class);
        verify(server, times(3)).addTool(added.capture());
        added.getAllValues().forEach(spec -> descriptions.add(spec.tool().description()));
        assertEquals(List.of("old", "new", "new"), descriptions);
    }
}
