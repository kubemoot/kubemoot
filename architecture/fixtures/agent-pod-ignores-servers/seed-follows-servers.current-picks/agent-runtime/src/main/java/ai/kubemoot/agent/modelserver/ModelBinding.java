package ai.kubemoot.agent.modelserver;

public final class ModelBinding {
    public static String endpoint(AgentProperties properties) {
        return values().getOrDefault("KUBEMOOT_MODEL_ENDPOINT", properties.model().endpoint());
    }

    public static String triageModelId(AgentProperties properties) {
        return properties.triageModel().modelId().orElse("");
    }
}
