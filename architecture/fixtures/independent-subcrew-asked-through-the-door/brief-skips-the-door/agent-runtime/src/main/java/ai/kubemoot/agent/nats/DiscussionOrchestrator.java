package ai.kubemoot.agent.nats;

class DiscussionOrchestrator {
    private void briefSubcrew(Turn turn, String crew, String brief) {
        var result = natsProvider.getConnection().publish(subject, brief.getBytes());
    }

    private void other() {
    }
}
