package ai.kubemoot.agent.context;

import dev.langchain4j.data.message.AiMessage;
import dev.langchain4j.data.message.UserMessage;
import dev.langchain4j.model.chat.ChatModel;
import dev.langchain4j.model.chat.request.ChatRequest;
import dev.langchain4j.model.chat.response.ChatResponse;
import dev.langchain4j.model.output.TokenUsage;
import org.junit.jupiter.api.Test;

import java.util.List;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertSame;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.when;

class MeteredChatModelTest {

    private static final ChatRequest REQUEST = ChatRequest.builder().messages(UserMessage.from("hi")).build();

    private static ContextMeter measured() {
        var meter = new ContextMeter();
        meter.promptRendered("p");
        meter.toolsOffered(List.of());
        return meter;
    }

    private static ChatResponse reply(TokenUsage usage) {
        return ChatResponse.builder().aiMessage(new AiMessage("ok")).tokenUsage(usage).build();
    }

    @Test
    void theServersPromptTokensAreRecordedUnderTheModelCalled() {
        var delegate = mock(ChatModel.class);
        var response = reply(new TokenUsage(4321, 10));
        when(delegate.chat(any(ChatRequest.class))).thenReturn(response);
        var meter = measured();

        assertSame(response, new MeteredChatModel(delegate, meter, "qwen").chat(REQUEST));

        var m = meter.snapshot().orElseThrow().models().get(0);
        assertEquals("qwen", m.name());
        assertEquals(4321, m.lastPromptTokens());
    }

    @Test
    void aServerThatReturnsNoUsageLeavesNoFigures() {
        var delegate = mock(ChatModel.class);
        when(delegate.chat(any(ChatRequest.class))).thenReturn(reply(null));
        var meter = measured();
        new MeteredChatModel(delegate, meter, "qwen").chat(REQUEST);
        assertTrue(meter.snapshot().orElseThrow().models().isEmpty());

        when(delegate.chat(any(ChatRequest.class))).thenReturn(reply(new TokenUsage(null, 7)));
        new MeteredChatModel(delegate, meter, "qwen").chat(REQUEST);
        assertTrue(meter.snapshot().orElseThrow().models().isEmpty(), "output tokens alone are not a prompt count");
    }

    @Test
    void aFailedCallPassesItsExceptionAndRecordsNothing() {
        var delegate = mock(ChatModel.class);
        when(delegate.chat(any(ChatRequest.class))).thenThrow(new IllegalStateException("down"));
        var meter = measured();
        assertThrows(IllegalStateException.class, () -> new MeteredChatModel(delegate, meter, "qwen").chat(REQUEST));
        assertTrue(meter.snapshot().orElseThrow().models().isEmpty());
    }
}
