package ai.kubemoot.agent.chat;

import ai.kubemoot.agent.mcp.McpClientService;
import ai.kubemoot.agent.nats.AgentHeartbeatService;
import ai.kubemoot.agent.nats.DiscussionOrchestrator;
import ai.kubemoot.agent.rag.RagClient;
import com.fasterxml.jackson.databind.ObjectMapper;
import dev.langchain4j.agent.tool.ToolExecutionRequest;
import dev.langchain4j.agent.tool.ToolSpecification;
import dev.langchain4j.data.message.AiMessage;
import dev.langchain4j.data.message.ChatMessage;
import dev.langchain4j.data.message.UserMessage;
import dev.langchain4j.model.chat.ChatModel;
import dev.langchain4j.model.chat.request.ChatRequest;
import dev.langchain4j.model.chat.response.ChatResponse;
import dev.langchain4j.model.output.TokenUsage;
import dev.langchain4j.service.tool.ToolExecutor;
import org.junit.jupiter.api.Test;

import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.concurrent.ConcurrentHashMap;
import java.util.concurrent.CyclicBarrier;
import java.util.concurrent.ExecutionException;
import java.util.concurrent.Executors;
import java.util.concurrent.Future;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.TimeoutException;
import java.util.concurrent.atomic.AtomicInteger;
import java.util.stream.Collectors;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.when;

/** Reading turns of one agent that run at once: each its own conversation, reads and tool-call allowance. */
class ReadingTurnsSideBySideTest {

    private static final int ALLOWANCE = 4;
    private static final List<String> TASKS = List.of("alpha", "bravo", "charlie");

    @Test
    void eachTurnHasItsOwnConversationItsOwnReadsAndItsOwnAllowance()
            throws InterruptedException, ExecutionException, TimeoutException {
        var allHaveStarted = new CyclicBarrier(TASKS.size());
        Map<String, AtomicInteger> calls = new ConcurrentHashMap<>();
        Set<String> mixed = ConcurrentHashMap.newKeySet();
        var model = mock(ChatModel.class);
        when(model.chat(any(ChatRequest.class))).thenAnswer(inv -> {
            ChatRequest request = inv.getArgument(0);
            String own = tasksIn(request.messages()).get(0);
            if (tasksIn(request.messages()).size() > 1) {
                mixed.add(own);
            }
            int call = calls.computeIfAbsent(own, k -> new AtomicInteger()).incrementAndGet();
            if (call == 1) {
                allHaveStarted.await(10, TimeUnit.SECONDS); // every turn is under way before any goes on
            }
            return call > ALLOWANCE ? reply(new AiMessage(own + " report")) : reply(AiMessage.from(List.of(
                    ToolExecutionRequest.builder().id(own + call).name("workspace_head")
                            .arguments("{\"key\":\"" + own + "/" + call + "\"}").build())));
        });
        var service = service(model);
        var pool = Executors.newFixedThreadPool(TASKS.size());
        try {
            Map<String, Future<Set<String>>> turns = new LinkedHashMap<>();
            TASKS.forEach(task -> turns.put(task, pool.submit(() -> read(service, task))));

            for (var turn : turns.entrySet()) {
                Set<String> keys = turn.getValue().get(30, TimeUnit.SECONDS);
                String own = turn.getKey();
                assertEquals(ALLOWANCE, keys.size(), own + " read with every call of its allowance: " + keys);
                assertTrue(keys.stream().allMatch(k -> k.startsWith(own + "/")), own + " noted " + keys);
                assertEquals(ALLOWANCE + 1, calls.get(own).get(), "the allowance, then the closing report");
            }
        } finally {
            pool.shutdownNow();
        }
        assertEquals(Set.of(), mixed, "no turn saw another's conversation");
    }

    private static Set<String> read(ChatService service, String task) {
        try (var scope = ReadingScope.bind()) {
            try {
                service.directChat(new ChatService.ChatRequest("t1#" + task, "TASK:" + task, null, "t1"), true);
            } catch (ToolCallFailure limit) {
                // the turn limit: what the turn read still counts
            }
            return scope.keys();
        }
    }

    private static List<String> tasksIn(List<ChatMessage> messages) {
        return messages.stream().filter(UserMessage.class::isInstance).map(m -> ((UserMessage) m).singleText())
                .filter(t -> t.startsWith("TASK:")).map(t -> t.substring(5)).distinct()
                .collect(Collectors.toList());
    }

    private static ChatResponse reply(AiMessage message) {
        var response = mock(ChatResponse.class);
        when(response.aiMessage()).thenReturn(message);
        when(response.tokenUsage()).thenReturn(new TokenUsage(100, 20));
        return response;
    }

    private static ChatService service(ChatModel model) {
        var mcpClient = mock(McpClientService.class);
        var executor = mock(ToolExecutor.class);
        when(executor.execute(any(), any())).thenReturn("{\"rows\":[]}");
        Map<ToolSpecification, ToolExecutor> tools = new LinkedHashMap<>();
        tools.put(ToolSpecification.builder().name("workspace_head").description("head").build(), executor);
        when(mcpClient.getToolSpecifications()).thenReturn(tools);
        return new ChatService(model, mock(RagClient.class), mcpClient, mock(DiscussionOrchestrator.class),
                ChatServiceToolLoopTest.stubProperties(ALLOWANCE, "tooler"), mock(AgentHeartbeatService.class),
                new ObjectMapper(), null, null, null, null, null, null, null, null, null);
    }
}
