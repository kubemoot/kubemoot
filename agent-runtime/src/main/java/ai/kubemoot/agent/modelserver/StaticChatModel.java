package ai.kubemoot.agent.modelserver;

import ai.kubemoot.agent.config.AgentProperties;
import dev.langchain4j.model.chat.ChatModel;
import jakarta.enterprise.context.ApplicationScoped;
import jakarta.enterprise.inject.Produces;
import dev.langchain4j.model.chat.Capability;
import dev.langchain4j.model.chat.listener.ChatModelListener;
import dev.langchain4j.model.chat.request.ChatRequest;
import dev.langchain4j.model.chat.request.ChatRequestParameters;
import dev.langchain4j.model.chat.response.ChatResponse;
import java.time.Duration;
import java.util.List;
import java.util.Set;
import java.util.function.Supplier;
import org.eclipse.microprofile.config.inject.ConfigProperty;

/**
 * The agent's static fallback chat model: the model bound to the agent, called on its static endpoint
 * through the OpenAI-compatible API. It is built by {@link ChatModelPool}, the one place chat models are
 * built, so the fallback speaks the same API as every scheduled call and works against Ollama, vLLM or
 * a hosted endpoint alike. The endpoint is an OpenAI-compatible base URL ({@code kubemoot.model.endpoint});
 * Ollama serves it at {@code /v1}. Which model and endpoint it calls is read per request from the
 * operator's {@link ModelBinding}, so a ModelServer joining or leaving needs no restart.
 */
@ApplicationScoped
public class StaticChatModel {

    /** The per-call timeout, {@code kubemoot.model.timeout} (KUBEMOOT_MODEL_TIMEOUT); stays below the tool-loop cap. */
    static final String TIMEOUT_SETTING = "kubemoot.model.timeout";

    @Produces
    @ApplicationScoped
    public ChatModel staticChatModel(ChatModelPool pool, AgentProperties properties,
                              @ConfigProperty(name = TIMEOUT_SETTING, defaultValue = "120s") Duration timeout) {
        return new Live(() -> {
            var model = properties.model();
            var bound = ModelBinding.choice(properties);
            return pool.forEndpoint(ChatEngines.forType(bound.server()), bound.endpoint(), bound.model().orElse(model.model()),
                    model.temperature().orElse(null), model.maxTokens(), timeout, model.think().orElse(null));
        });
    }

    /**
     * A chat model that asks, for every request, which model and endpoint the operator has bound
     * now ({@link ModelBinding}), so the fallback follows the cluster instead of what was bound
     * when the pod started. The pool keeps one built model per binding.
     */
    static final class Live implements ChatModel {
        private final Supplier<ChatModel> current;

        Live(Supplier<ChatModel> current) {
            this.current = current;
        }

        @Override
        public ChatResponse chat(ChatRequest request) {
            return current.get().chat(request);
        }

        @Override
        public ChatResponse doChat(ChatRequest request) {
            return current.get().chat(request);
        }

        @Override
        public ChatRequestParameters defaultRequestParameters() {
            return current.get().defaultRequestParameters();
        }

        @Override
        public Set<Capability> supportedCapabilities() {
            return current.get().supportedCapabilities();
        }

        @Override
        public List<ChatModelListener> listeners() {
            return current.get().listeners();
        }
    }
}
