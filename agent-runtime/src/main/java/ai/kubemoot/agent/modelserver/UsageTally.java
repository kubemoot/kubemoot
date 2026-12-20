package ai.kubemoot.agent.modelserver;

import dev.langchain4j.model.ModelProvider;
import dev.langchain4j.model.chat.Capability;
import dev.langchain4j.model.chat.ChatModel;
import dev.langchain4j.model.chat.ChatRequestOptions;
import dev.langchain4j.model.chat.request.ChatRequest;
import dev.langchain4j.model.chat.request.ChatRequestParameters;
import dev.langchain4j.model.chat.response.ChatResponse;
import dev.langchain4j.model.output.TokenUsage;

import java.util.Set;
import java.util.concurrent.atomic.AtomicLong;

/**
 * The token counts a call's model server reported, summed over every request the call sent. A tool
 * loop sends several; counting each as it returns means a loop that fails on its fourth request still
 * reports the first three. A request whose reply carried no usage adds nothing: the figures are the
 * server's own, never an estimate.
 */
public final class UsageTally {

    private final AtomicLong prompt = new AtomicLong();
    private final AtomicLong completion = new AtomicLong();

    /** The model that adds each reply's usage to this tally. */
    public ChatModel counting(ChatModel delegate) {
        return new Counting(delegate);
    }

    /** What the server has reported so far. */
    public CallUsage total() {
        return new CallUsage(prompt.get(), completion.get());
    }

    private final class Counting implements ChatModel {

        private final ChatModel delegate;

        Counting(ChatModel delegate) {
            this.delegate = delegate;
        }

        private void add(ChatResponse response) {
            TokenUsage usage = response == null ? null : response.tokenUsage();
            if (usage == null) {
                return;
            }
            if (usage.inputTokenCount() != null) {
                prompt.addAndGet(Math.max(0, usage.inputTokenCount()));
            }
            if (usage.outputTokenCount() != null) {
                completion.addAndGet(Math.max(0, usage.outputTokenCount()));
            }
        }

        @Override
        public ChatResponse chat(ChatRequest request) {
            ChatResponse response = delegate.chat(request);
            add(response);
            return response;
        }

        @Override
        public ChatResponse chat(ChatRequest request, ChatRequestOptions options) {
            ChatResponse response = delegate.chat(request, options);
            add(response);
            return response;
        }

        @Override
        public ChatRequestParameters defaultRequestParameters() {
            return delegate.defaultRequestParameters();
        }

        @Override
        public Set<Capability> supportedCapabilities() {
            return delegate.supportedCapabilities();
        }

        @Override
        public ModelProvider provider() {
            return delegate.provider();
        }
    }
}
