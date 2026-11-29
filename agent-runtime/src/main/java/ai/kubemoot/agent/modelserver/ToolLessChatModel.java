package ai.kubemoot.agent.modelserver;

import dev.langchain4j.data.message.ChatMessage;
import dev.langchain4j.data.message.SystemMessage;
import dev.langchain4j.model.chat.ChatModel;
import dev.langchain4j.model.chat.ChatRequestOptions;
import dev.langchain4j.model.chat.request.ChatRequest;
import dev.langchain4j.model.chat.response.ChatResponse;

import java.util.ArrayList;
import java.util.List;

/**
 * A chat model for a call placed on a model that cannot call tools, because no available
 * model could. It sends the request without its tool definitions, and tells the model the
 * platform fact that it has no tools this turn, so the agent answers from general knowledge
 * and says so instead of waiting for a tool that never answers.
 */
public final class ToolLessChatModel implements ChatModel {

    /** The capability name a model must carry to be offered tools. */
    public static final String TOOL_CALLING = "tool-calling";

    /** The fact the turn's input carries. */
    public static final String FACT = "No model with tool calling was available for this turn, so you have no tools. "
            + "Answer from general knowledge and say so, for example: \"I had no tool-capable model, so this is "
            + "from general knowledge, not the live system.\" Do not claim to have checked anything.";

    private final ChatModel delegate;

    public ToolLessChatModel(ChatModel delegate) {
        this.delegate = delegate;
    }

    @Override
    public ChatResponse chat(ChatRequest request) {
        return delegate.chat(withoutTools(request));
    }

    @Override
    public ChatResponse chat(ChatRequest request, ChatRequestOptions options) {
        return delegate.chat(withoutTools(request), options);
    }

    /** The request without tool definitions, carrying the fact after its leading system messages. */
    static ChatRequest withoutTools(ChatRequest request) {
        List<ChatMessage> messages = new ArrayList<>(request.messages());
        int at = 0;
        while (at < messages.size() && messages.get(at) instanceof SystemMessage) {
            at++;
        }
        messages.add(at, SystemMessage.from(FACT));
        var p = request.parameters();
        var noTools = dev.langchain4j.model.chat.request.ChatRequestParameters.builder()
                .modelName(p.modelName()).temperature(p.temperature()).topP(p.topP()).topK(p.topK())
                .frequencyPenalty(p.frequencyPenalty()).presencePenalty(p.presencePenalty())
                .maxOutputTokens(p.maxOutputTokens()).stopSequences(p.stopSequences())
                .responseFormat(p.responseFormat()).build();
        return ChatRequest.builder().messages(messages).parameters(noTools).build();
    }

    @Override
    public dev.langchain4j.model.chat.request.ChatRequestParameters defaultRequestParameters() {
        return delegate.defaultRequestParameters();
    }

    @Override
    public java.util.Set<dev.langchain4j.model.chat.Capability> supportedCapabilities() {
        return delegate.supportedCapabilities();
    }

    @Override
    public dev.langchain4j.model.ModelProvider provider() {
        return delegate.provider();
    }
}
