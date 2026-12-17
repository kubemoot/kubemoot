package ai.kubemoot.agent.modelserver;

import dev.langchain4j.agent.tool.ToolSpecification;
import dev.langchain4j.data.message.AiMessage;
import dev.langchain4j.data.message.SystemMessage;
import dev.langchain4j.data.message.UserMessage;
import dev.langchain4j.model.chat.ChatModel;
import dev.langchain4j.model.chat.request.ChatRequest;
import dev.langchain4j.model.chat.request.ToolChoice;
import dev.langchain4j.model.openai.OpenAiChatRequestParameters;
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
        assertEquals(ToolLessChatModel.fact(), ((SystemMessage) messages.get(2)).text());
        assertEquals("question", ((UserMessage) messages.get(3)).singleText());
        assertTrue(ToolLessChatModel.fact().contains("no tool-capable model"), "the agent is told what to say");
    }

    @Test
    void aRequestWithNoSystemMessageGetsTheFactFirstAndOneWithNoToolsIsStillTold() {
        var inner = new Recording();
        var reply = new ToolLessChatModel(inner).chat(ChatRequest.builder().messages(UserMessage.from("q")).build());
        assertEquals("ok", reply.aiMessage().text());
        assertEquals(ToolLessChatModel.fact(), ((SystemMessage) inner.sent.get(0).messages().get(0)).text());
        assertEquals(2, inner.sent.get(0).messages().size());
    }

    @Test
    void everyOtherRequestParameterSurvives() {
        var spec = ToolSpecification.builder().name("lookup").description("d").build();
        var parameters = OpenAiChatRequestParameters.builder()
                .modelName("m").temperature(0.3).topP(0.9).maxOutputTokens(77).stopSequences(List.of("END"))
                .seed(42).reasoningEffort("low").user("u").customParameters(java.util.Map.of("k", "v"))
                .toolSpecifications(spec).toolChoice(ToolChoice.REQUIRED).parallelToolCalls(true).build();
        var inner = new Recording();

        new ToolLessChatModel(inner).chat(ChatRequest.builder().messages(UserMessage.from("q")).parameters(parameters).build());

        var sent = (OpenAiChatRequestParameters) inner.sent.get(0).parameters();
        assertEquals("m", sent.modelName());
        assertEquals(0.3, sent.temperature());
        assertEquals(0.9, sent.topP());
        assertEquals(77, sent.maxOutputTokens());
        assertEquals(List.of("END"), sent.stopSequences());
        assertEquals(42, sent.seed());
        assertEquals("low", sent.reasoningEffort());
        assertEquals("u", sent.user());
        assertEquals(java.util.Map.of("k", "v"), sent.customParameters());
        assertTrue(sent.toolSpecifications() == null || sent.toolSpecifications().isEmpty());
        assertEquals(null, sent.toolChoice(), "no tool choice without tools");
        assertEquals(null, sent.parallelToolCalls(), "no parallel tool calls without tools");
    }

    @Test
    void plainParametersLoseOnlyTheirToolFields() {
        var spec = ToolSpecification.builder().name("lookup").description("d").build();
        var parameters = dev.langchain4j.model.chat.request.ChatRequestParameters.builder()
                .temperature(0.5).maxOutputTokens(10).toolSpecifications(spec).toolChoice(ToolChoice.AUTO).build();

        var kept = ToolLessChatModel.withoutToolFields(parameters);

        assertEquals(0.5, kept.temperature());
        assertEquals(10, kept.maxOutputTokens());
        assertTrue(kept.toolSpecifications() == null || kept.toolSpecifications().isEmpty());
        assertEquals(null, kept.toolChoice());
    }
}
