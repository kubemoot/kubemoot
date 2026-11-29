package ai.kubemoot.agent.modelserver;

import dev.langchain4j.agent.tool.ToolSpecification;
import dev.langchain4j.data.message.AiMessage;
import dev.langchain4j.data.message.SystemMessage;
import dev.langchain4j.data.message.UserMessage;
import dev.langchain4j.model.chat.ChatModel;
import dev.langchain4j.model.chat.request.ChatRequest;
import dev.langchain4j.model.chat.response.ChatResponse;
import org.junit.jupiter.api.Test;

import java.util.ArrayList;
import java.util.List;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;

/** A call on a model without tool calling sends no tool definitions and carries the platform fact. */
class ToolLessChatModelTest {

    /** Records the requests it is sent. */
    private static final class Recording implements ChatModel {
        final List<ChatRequest> sent = new ArrayList<>();

        @Override
        public ChatResponse chat(ChatRequest request) {
            sent.add(request);
            return ChatResponse.builder().aiMessage(AiMessage.from("ok")).build();
        }
    }

    private static ChatRequest withTools() {
        var spec = ToolSpecification.builder().name("lookup").description("d").build();
        return ChatRequest.builder()
                .messages(SystemMessage.from("role"), SystemMessage.from("rules"), UserMessage.from("question"))
                .toolSpecifications(spec).build();
    }

    @Test
    void sendsNoToolDefinitions() {
        var inner = new Recording();
        new ToolLessChatModel(inner).chat(withTools());
        assertTrue(inner.sent.get(0).toolSpecifications() == null || inner.sent.get(0).toolSpecifications().isEmpty(),
                "a tool-less call must not offer tools");
    }

    @Test
    void theTurnInputCarriesTheFactAfterTheLeadingSystemMessages() {
        var inner = new Recording();
        new ToolLessChatModel(inner).chat(withTools());
        var messages = inner.sent.get(0).messages();
        assertEquals(4, messages.size());
        assertEquals("role", ((SystemMessage) messages.get(0)).text());
        assertEquals("rules", ((SystemMessage) messages.get(1)).text());
        assertEquals(ToolLessChatModel.FACT, ((SystemMessage) messages.get(2)).text());
        assertEquals("question", ((UserMessage) messages.get(3)).singleText());
        assertTrue(ToolLessChatModel.FACT.contains("no tool-capable model"), "the agent is told what to say");
    }

    @Test
    void aRequestWithNoSystemMessageGetsTheFactFirstAndOneWithNoToolsIsStillTold() {
        var inner = new Recording();
        var reply = new ToolLessChatModel(inner).chat(ChatRequest.builder().messages(UserMessage.from("q")).build());
        assertEquals("ok", reply.aiMessage().text());
        assertEquals(ToolLessChatModel.FACT, ((SystemMessage) inner.sent.get(0).messages().get(0)).text());
        assertEquals(2, inner.sent.get(0).messages().size());
    }
}
