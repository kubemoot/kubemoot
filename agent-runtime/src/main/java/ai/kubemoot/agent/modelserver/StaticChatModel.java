package ai.kubemoot.agent.modelserver;

import ai.kubemoot.agent.config.AgentProperties;
import dev.langchain4j.model.chat.ChatModel;
import jakarta.enterprise.context.ApplicationScoped;
import jakarta.enterprise.inject.Produces;
import java.time.Duration;
import org.eclipse.microprofile.config.inject.ConfigProperty;

/**
 * The agent's static fallback chat model: the model bound to the agent, called on its static endpoint
 * through the OpenAI-compatible API. It is built by {@link ChatModelPool}, the one place chat models are
 * built, so the fallback speaks the same API as every scheduled call and works against Ollama, vLLM or
 * a hosted endpoint alike. The endpoint is an OpenAI-compatible base URL ({@code kubemoot.model.endpoint});
 * Ollama serves it at {@code /v1}.
 */
@ApplicationScoped
public class StaticChatModel {

    /** The per-call timeout, {@code kubemoot.model.timeout} (KUBEMOOT_MODEL_TIMEOUT); stays below the tool-loop cap. */
    static final String TIMEOUT_SETTING = "kubemoot.model.timeout";

    @Produces
    @ApplicationScoped
    public ChatModel staticChatModel(ChatModelPool pool, AgentProperties properties,
                              @ConfigProperty(name = TIMEOUT_SETTING, defaultValue = "120s") Duration timeout) {
        var model = properties.model();
        return pool.forEndpoint(ChatEngines.forType(model.server()), model.endpoint(), model.model(),
                model.temperature().orElse(null), model.maxTokens(), timeout, model.think().orElse(null));
    }
}
