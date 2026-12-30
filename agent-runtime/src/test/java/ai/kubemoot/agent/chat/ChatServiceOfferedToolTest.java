package ai.kubemoot.agent.chat;

import ai.kubemoot.agent.mcp.McpClientService;
import ai.kubemoot.agent.modelserver.CandidatePolicy;
import ai.kubemoot.agent.modelserver.ChatModelPool;
import ai.kubemoot.agent.nats.AgentHeartbeatService;
import ai.kubemoot.agent.nats.DiscussionOrchestrator;
import ai.kubemoot.agent.rag.RagClient;
import com.fasterxml.jackson.databind.ObjectMapper;
import dev.langchain4j.agent.tool.ToolExecutionRequest;
import dev.langchain4j.agent.tool.ToolSpecification;
import dev.langchain4j.data.message.AiMessage;
import dev.langchain4j.data.message.ToolExecutionResultMessage;
import dev.langchain4j.model.chat.ChatModel;
import dev.langchain4j.model.chat.StreamingChatModel;
import dev.langchain4j.model.chat.request.ChatRequest;
import dev.langchain4j.model.chat.response.ChatResponse;
import dev.langchain4j.model.chat.response.StreamingChatResponseHandler;
import dev.langchain4j.model.output.TokenUsage;
import dev.langchain4j.exception.InvalidRequestException;
import org.junit.jupiter.api.Test;

import java.util.ArrayDeque;
import java.util.ArrayList;
import java.util.List;
import java.util.Map;
import java.util.Optional;

import static org.junit.jupiter.api.Assertions.*;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.ArgumentMatchers.anyInt;
import static org.mockito.ArgumentMatchers.anyString;
import static org.mockito.Mockito.*;


/** A coordinator call that offers one built-in tool, against a stub model that calls it and one that does not. */
class ChatServiceOfferedToolTest {

    private static final String TOOL = "brief_again";
    private static final String PROSE = "the answer";

    private final List<ChatRequest> sent = new ArrayList<>();
    private final ArrayDeque<AiMessage> replies = new ArrayDeque<>();
    private final List<ToolExecutionRequest> taken = new ArrayList<>();
    private final ArrayDeque<RuntimeException> failures = new ArrayDeque<>();
    private List<String> unmet = List.of();
    private int failsAt = 1;

    private ChatService service() {
        var model = mock(StreamingChatModel.class);
        doAnswer(inv -> {
            sent.add(inv.getArgument(0));
            StreamingChatResponseHandler handler = inv.getArgument(1);
            if (replies.isEmpty() || (!failures.isEmpty() && sent.size() == failsAt)) {
                handler.onError(failures.poll());
                return null;
            }
            handler.onCompleteResponse(ChatResponse.builder().aiMessage(replies.poll())
                    .tokenUsage(new TokenUsage(10, 5)).build());
            return null;
        }).when(model).chat(any(ChatRequest.class), any(StreamingChatResponseHandler.class));
        var pool = mock(ChatModelPool.class);
        when(pool.streamingForEndpoint(any(), anyString(), anyString(), any(), anyInt(), any(), any()))
                .thenReturn(model);
        var policy = new CandidatePolicy(new ObjectMapper(), Optional.empty(), Optional.empty(),
                CandidatePolicy.DEFAULT_TOLERANCE, 0L, 0L);
        var published = org.mockito.Mockito.spy(policy);
        doReturn(unmet).when(published).mullingUnmetOf(any());
        var mcp = mock(McpClientService.class);
        when(mcp.getToolSpecifications()).thenReturn(Map.of());
        return new ChatService(mock(ChatModel.class), mock(RagClient.class), mcp, mock(DiscussionOrchestrator.class),
                ChatServiceToolLoopTest.stubProperties(3, "tooler"), mock(AgentHeartbeatService.class),
                new ObjectMapper(), null, pool, null, null, null, null, published, null, null);
    }

    private OfferedTool tool(Optional<String> refusal) {
        return new OfferedTool() {
            @Override
            public ToolSpecification spec() {
                return ToolSpecification.builder().name(TOOL).build();
            }

            @Override
            public Optional<String> take(List<ToolExecutionRequest> calls) {
                taken.addAll(calls);
                return refusal;
            }
        };
    }

    private static AiMessage calling() {
        return AiMessage.from(ToolExecutionRequest.builder().id("c1").name(TOOL).arguments("{}").build());
    }

    @Test
    void aModelThatDoesNotCallTheToolAnswersInOneRequestThatCarriedIt() {
        replies.add(new AiMessage(PROSE));

        var result = service().simpleLlmCallOffering("system", "question", tool(Optional.empty()));

        assertEquals(PROSE, result.text());
        assertEquals(1, sent.size());
        assertEquals(TOOL, sent.getFirst().toolSpecifications().getFirst().name());
        assertTrue(taken.isEmpty());
    }

    @Test
    void aCallTheToolTakesEndsTheExchangeWithNoText() {
        replies.add(calling());

        var result = service().simpleLlmCallOffering("system", "question", tool(Optional.empty()));

        assertEquals("", result.text());
        assertEquals(1, sent.size());
        assertEquals(1, taken.size());
        assertEquals(10, result.inputTokens());
    }

    @Test
    void aRefusedCallIsAnsweredAndTheReplyIsWrittenWithoutTheTool() {
        replies.add(calling());
        replies.add(new AiMessage(PROSE));

        var result = service().simpleLlmCallOffering("system", "question", tool(Optional.of("no such agent")));

        assertEquals(PROSE, result.text());
        assertEquals(2, sent.size());
        assertTrue(sent.get(1).toolSpecifications() == null || sent.get(1).toolSpecifications().isEmpty());
        var last = assertInstanceOf(ToolExecutionResultMessage.class, sent.get(1).messages().getLast());
        assertEquals("no such agent", last.text());
        assertEquals(20, result.inputTokens(), "both requests of the exchange are counted");
    }

    @Test
    void aPlainCoordinatorCallCarriesNoTool() {
        replies.add(new AiMessage(PROSE));

        service().simpleLlmCallWithTokens("system", "question");

        var specs = sent.getFirst().toolSpecifications();
        assertTrue(specs == null || specs.isEmpty());
    }

    @Test
    void aModelPublishedAsUnableToCallToolsIsSentNone() {
        unmet = List.of("tool-calling");
        replies.add(new AiMessage(PROSE));

        var result = service().simpleLlmCallOffering("system", "question", tool(Optional.empty()));

        assertEquals(PROSE, result.text());
        assertTrue(noTools(sent.getFirst()));
    }

    @Test
    void aServerThatRefusesTheToolIsAskedOnceMoreWithoutIt() {
        failures.add(new InvalidRequestException("model does not support tools"));
        replies.add(new AiMessage(PROSE));

        var result = service().simpleLlmCallOffering("system", "question", tool(Optional.empty()));

        assertEquals(PROSE, result.text());
        assertEquals(2, sent.size());
        assertTrue(noTools(sent.get(1)));
        assertTrue(taken.isEmpty());
    }

    @Test
    void aFailedFollowUpAfterARefusedCallFailsTheCall() {
        replies.add(calling());
        replies.add(new AiMessage(PROSE));
        failures.add(new IllegalStateException("server gone"));
        failsAt = 2;
        var service = service();
        var offered = tool(Optional.of("no such agent"));

        assertThrows(IllegalStateException.class,
                () -> service.simpleLlmCallOffering("system", "question", offered));
        assertEquals(2, sent.size(), "no third request");
    }

    private static boolean noTools(ChatRequest request) {
        return request.toolSpecifications() == null || request.toolSpecifications().isEmpty();
    }
}
