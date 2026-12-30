package ai.kubemoot.agent.nats;

class DiscussionOrchestrator {

    boolean enterSecondGathering(ThreadState state, List<String> agents) {
        state.pendingEvaluations.clear();
        boolean logged = events.briefedAgain(state);
        enterPhase(state, SecondBrief.REASON);
        return logged;
    }

    private void runSynthesis(ThreadState state) {
        var offer = secondBrief.offer(state);
        var result = synthesize(prompt, conversation, state.threadId, offer.orElse(null));
        if (offer.isPresent() && secondBrief.carryOut(state, offer.get(), result.in(), result.out())) {
            return;
        }
        if (state.hasUnverified()) {
            enterSecondGathering(state, state.unverifiedAgents());
            return;
        }
        publishSynthesis(state, result);
    }
}
