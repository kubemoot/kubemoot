package ai.kubemoot.agent.nats;

final class SecondBrief {

    Optional<SecondBriefTool> offer(ThreadState state) {
        if (!enabled() || state.secondBrief.taken() || state.stopped) {
            return Optional.empty();
        }
        var agents = gatherers(coordinator.loadCrewResumes());
        return agents.isEmpty() ? Optional.empty() : Optional.of(new SecondBriefTool(agents));
    }

    boolean carryOut(ThreadState state, SecondBriefTool tool, long tokensIn, long tokensOut) {
        if (!state.secondBrief.claim(tool.asks(), tokensIn, tokensOut)) {
            return false;
        }
        var agents = state.secondBrief.asks().stream().map(SecondBriefState.Ask::agent).toList();
        if (coordinator.enterSecondGathering(state, agents)) {
            state.secondBrief.asks().forEach(ask -> publish(state, ask));
        }
        return true;
    }
}
