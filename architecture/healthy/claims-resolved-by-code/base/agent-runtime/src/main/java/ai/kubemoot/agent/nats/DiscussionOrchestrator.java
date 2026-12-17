package ai.kubemoot.agent.nats;

final class DiscussionOrchestrator {
    String formatThread() {
        var claimsOfThread = claimsWiring.reading().of("t");
        return claimsOfThread.read(msg.agentName, msg.content, msg.evidence);
    }
}
