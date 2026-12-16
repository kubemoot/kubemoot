package ai.kubemoot.agent.nats;

class DiscussionOrchestrator {
    private void briefSubcrew(Turn turn, String crew, String brief) {
        var result = chatService.callToolFor(caller, "ask_crew", Map.of("crew", crew, "question", brief));
    }

    private void other() {
    }
}
