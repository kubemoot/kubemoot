package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.chat.CallHeaders;
import ai.kubemoot.agent.chat.ChatService;
import ai.kubemoot.agent.chat.UnreadResult;
import ai.kubemoot.agent.rag.ResumeSearchClient;
import com.fasterxml.jackson.databind.ObjectMapper;
import io.nats.client.Connection;
import io.nats.client.ObjectStore;
import io.nats.client.api.ObjectInfo;
import io.nats.client.impl.Headers;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import org.mockito.ArgumentCaptor;

import java.io.OutputStream;
import java.nio.charset.StandardCharsets;
import java.time.Instant;
import java.util.List;
import java.util.Map;

import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.ArgumentMatchers.anyString;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.timeout;
import static org.mockito.Mockito.verify;
import static org.mockito.Mockito.when;

/** The synthesis input of a thread whose signals list unread results. */
class DiscussionOrchestratorUnreadResultsTest {

    private static final ObjectMapper MAPPER = new ObjectMapper();
    private static final CrewScope SCOPE = new CrewScope("crew-ns", "demo");
    private static final String CALL_LINE = "[CALL key=k8s/001-pods_list tool=pods_list type=text/plain "
            + "bytes=5000 rows=unknown error=false]";

    private ChatService chat;
    private DiscussionOrchestrator orchestrator;

    @BeforeEach
    void setUp() throws Exception {
        var nats = mock(NatsConnectionProvider.class);
        var conn = mock(Connection.class);
        var store = mock(ObjectStore.class);
        when(nats.getConnection()).thenReturn(conn);
        when(nats.scope()).thenReturn(SCOPE);
        String key = DiscussionArtifacts.callKey(SCOPE, "t1", "k8s", 1, "pods_list");
        var headers = new Headers();
        headers.put(CallHeaders.OPERATION_NAME, CallHeaders.OPERATION_EXECUTE_TOOL);
        headers.put(CallHeaders.TOOL_NAME, "pods_list");
        headers.put(CallHeaders.AGENT_NAME, "k8s");
        var info = mock(ObjectInfo.class);
        when(info.getObjectName()).thenReturn(key);
        when(info.getSize()).thenReturn(5000L);
        when(info.getHeaders()).thenReturn(headers);
        when(conn.objectStore(SCOPE.workspaceBucket())).thenReturn(store);
        when(store.getList()).thenReturn(List.of(info));
        when(store.getInfo(key)).thenReturn(info);
        when(store.get(anyString(), any(OutputStream.class))).thenAnswer(call -> {
            ((OutputStream) call.getArgument(1)).write("x".repeat(5000).getBytes(StandardCharsets.UTF_8));
            return info;
        });
        chat = mock(ChatService.class);
        when(chat.simpleCallContextTokens()).thenReturn(java.util.OptionalLong.empty());
        orchestrator = new DiscussionOrchestrator(nats, DiscussionOrchestratorTest.stubProperties("general"), chat,
                mock(DiscussionMetrics.class), mock(LatencyTracker.class), mock(ResumeSearchClient.class));
    }

    private String synthesisInput(String finding) throws Exception {
        var state = new DiscussionOrchestrator.ThreadState("t1");
        var listed = List.of(new UnreadResult("k8s/001-pods_list", "pods_list", 5000, -1));
        state.messages.add(new DiscussionOrchestrator.MessageRecord("k8s", "agree", finding, "general", Instant.EPOCH,
                false, null, UnreadResults.received(MAPPER.valueToTree(Map.of("metadata",
                        Map.of(UnreadResult.METADATA_KEY, UnreadResult.toMetadata(listed)))), "k8s")));

        orchestrator.beginSynthesis(state, Instant.now());

        var conversation = ArgumentCaptor.forClass(String.class);
        verify(chat, timeout(5_000)).simpleLlmCallWithTokens(any(), conversation.capture());
        return conversation.getValue();
    }

    @Test
    void aThreadWithFactsShowsTheGroupLinesAndNoStoredBlock() throws Exception {
        String input = synthesisInput("Two pods restart.\n\n" + CALL_LINE);

        assertTrue(input.contains("from k8s, tool pods_list, stored results: 1, 5000 bytes"), input);
        assertFalse(input.contains(StoredResults.OPEN + "key="), input);
    }

    @Test
    void aThreadWithNoFactShowsTheStoredBlockAndTheGroupLines() throws Exception {
        String input = synthesisInput("[WORKSPACE agent=k8s calls=1 errors=0 prefix=k8s/]\n" + CALL_LINE);

        assertTrue(input.contains(StoredResults.OPEN + "key=k8s/001-pods_list tool=pods_list"), input);
        assertTrue(input.contains("complete=false"), input);
        assertTrue(input.contains("from k8s, tool pods_list, stored results: 1, 5000 bytes"), input);
    }
}
