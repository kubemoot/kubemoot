package ai.kubemoot.agent.chat;

public class ChatService {
    private MullingPick pickMullingChatModel(int promptCharCount, String kind) {
        var states = readStates();
        var staticModel = boundModel(states);
        return place(staticModel);
    }

    private String configuredModel() {
        return properties.model().model();
    }

    private String boundModel(java.util.List<ServerState> states) {
        return AvailableModels.bound(configuredModel(), states);
    }

    private MullingPick staticPick(String reason, String model, String endpoint) {
        if (!AvailableModels.isDeclared(model)) {
            throw new NoModelAvailableException("none");
        }
        return new MullingPick(chatModel, "", null, reason, model, endpoint, 0L);
    }
}
