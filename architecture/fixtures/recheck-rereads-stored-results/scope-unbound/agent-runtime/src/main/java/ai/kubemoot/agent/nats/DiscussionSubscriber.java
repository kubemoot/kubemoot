package ai.kubemoot.agent.nats;

class DiscussionSubscriber {

    void recheckAndRespond(String subject, PendingEvaluation evaluation) {
        try {
            runTurn(subject, evaluation);
        } finally {
            answering.remove();
        }
    }
}
