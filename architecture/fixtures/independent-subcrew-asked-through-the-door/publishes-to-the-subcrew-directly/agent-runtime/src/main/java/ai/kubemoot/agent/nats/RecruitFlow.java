package ai.kubemoot.agent.nats;

final class RecruitFlow {
    boolean onSignal() {
        conn.publish(subject, bytes);
        return requester.request(request) == Outcome.PUBLISHED;
    }
}
