package ai.kubemoot.agent.nats;

final class RecruitFlow {
    boolean onSignal() {
        return requester.request(request) == Outcome.PUBLISHED;
    }
}
