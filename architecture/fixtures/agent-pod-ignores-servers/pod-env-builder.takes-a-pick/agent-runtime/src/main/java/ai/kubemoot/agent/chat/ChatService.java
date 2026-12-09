package ai.kubemoot.agent.chat;

class ChatService {
    String staticEndpoint() {
        return ModelBinding.endpoint(properties);
    }
}
