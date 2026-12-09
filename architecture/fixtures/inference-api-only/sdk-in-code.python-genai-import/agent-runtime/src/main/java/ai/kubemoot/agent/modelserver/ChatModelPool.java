package ai.kubemoot.agent.modelserver;

import dev.langchain4j.model.openai.OpenAiChatModel;

class ChatModelPool {
    Object build() { return OpenAiChatModel.builder().build(); }
}
