package ai.kubemoot.agent.nats;

class DiscussionSubscriber {

    void recheckAndRespond(String subject, PendingEvaluation evaluation) {
        try (var ignored = RecheckScope.bind()) {
            runTurn(subject, evaluation);
        } finally {
            answering.remove();
        }
    }
}
