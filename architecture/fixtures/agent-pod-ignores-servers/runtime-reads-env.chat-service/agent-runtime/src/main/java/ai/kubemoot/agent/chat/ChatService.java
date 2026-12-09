package ai.kubemoot.agent.chat;

class ChatService {
    String staticEndpoint() {
        return properties.model().endpoint();
    }
}
