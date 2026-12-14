package ai.kubemoot.agent.modelserver;

import dev.langchain4j.data.message.AiMessage;
import dev.langchain4j.data.message.UserMessage;
import dev.langchain4j.model.chat.ChatModel;
import dev.langchain4j.model.chat.request.ChatRequest;
import dev.langchain4j.model.chat.response.ChatResponse;
import dev.langchain4j.model.output.TokenUsage;
import org.junit.jupiter.api.Tag;
import org.junit.jupiter.api.Test;

import java.util.ArrayDeque;
import java.util.Deque;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertThrows;

/** The tally of a call's usage: each request counted as it returns, and only what the server reported. */
@Tag("short")
class UsageTallyTest {

    private static final ChatRequest REQUEST = ChatRequest.builder().messages(UserMessage.from("hi")).build();

    /** A model that answers with each queued usage in turn (a null entry is a reply without usage), then fails. */
    private static ChatModel replying(TokenUsage... usages) {
        Deque<TokenUsage> queue = new ArrayDeque<>();
        for (TokenUsage u : usages) {
            queue.add(u == null ? new TokenUsage(null, null) : u);
        }
        return new ChatModel() {
            @Override
            public ChatResponse doChat(ChatRequest request) {
                if (queue.isEmpty()) {
                    throw new IllegalStateException("the server failed");
                }
                TokenUsage usage = queue.poll();
                return ChatResponse.builder().aiMessage(new AiMessage("ok")).tokenUsage(usage).build();
            }
        };
    }

    @Test
    void everyRequestOfALoopIsAdded() {
        var tally = new UsageTally();
        ChatModel model = tally.counting(replying(new TokenUsage(10, 4), new TokenUsage(20, 6)));

        model.chat(REQUEST);
        model.chat(REQUEST);

        assertEquals(new CallUsage(30, 10), tally.total());
    }

    @Test
    void aLoopThatFailsPartWayStillReportsTheRequestsThatReturned() {
        var tally = new UsageTally();
        ChatModel model = tally.counting(replying(new TokenUsage(10, 4)));

        model.chat(REQUEST);
        assertThrows(IllegalStateException.class, () -> model.chat(REQUEST));

        assertEquals(new CallUsage(10, 4), tally.total());
    }

    @Test
    void aReplyWithNoUsageAddsNothing_neverAnEstimate() {
        var tally = new UsageTally();
        ChatModel model = tally.counting(replying((TokenUsage) null));

        model.chat(REQUEST);

        assertEquals(CallUsage.NONE, tally.total());
        assertFalse(tally.total().reported());
    }

    @Test
    void aCallThatSentNothingReportsNothing() {
        assertEquals(CallUsage.NONE, new UsageTally().total());
    }
}
