package ai.kubemoot.agent.config;

public interface AgentProperties {
    Model model();

    interface Model {
        String endpoint();

        String model();
    }
}
