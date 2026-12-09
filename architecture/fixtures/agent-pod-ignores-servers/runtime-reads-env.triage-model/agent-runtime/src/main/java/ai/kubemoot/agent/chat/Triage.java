package ai.kubemoot.agent.chat;

class Triage {
    String id() {
        return properties.triageModel().modelId().orElse("");
    }
}
