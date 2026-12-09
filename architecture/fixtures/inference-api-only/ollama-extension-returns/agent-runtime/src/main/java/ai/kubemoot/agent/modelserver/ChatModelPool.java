package ai.kubemoot.agent.modelserver;

class ChatModelPool {
    Object build() { return OpenAiChatModel.builder().build(); }
}
