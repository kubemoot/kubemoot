package ai.kubemoot.agent.context;

import dev.langchain4j.model.chat.ChatModel;
import dev.langchain4j.model.chat.ChatRequestOptions;
import dev.langchain4j.model.chat.request.ChatRequest;
import dev.langchain4j.model.chat.response.ChatResponse;

/**
 * A chat model that hands the prompt tokens its server counted for each reply to a
 * {@link ContextMeter}, under the name of the model it called. It changes neither the reply nor
 * the exception.
 */
public final class MeteredChatModel implements ChatModel {

    private final ChatModel delegate;
    private final ContextMeter meter;
    private final String model;

    public MeteredChatModel(ChatModel delegate, ContextMeter meter, String model) {
        this.delegate = delegate;
        this.meter = meter;
        this.model = model;
    }

    @Override
    public ChatResponse chat(ChatRequest request) {
        return meter(delegate.chat(request));
    }

    @Override
    public ChatResponse chat(ChatRequest request, ChatRequestOptions options) {
        return meter(delegate.chat(request, options));
    }

    private ChatResponse meter(ChatResponse response) {
        var usage = response == null ? null : response.tokenUsage();
        meter.promptTokens(model, usage == null ? null : usage.inputTokenCount());
        return response;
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
