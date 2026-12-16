package ai.kubemoot.agent.nats;

class DiscussionOrchestrator {
    void applyToThread() {
        if (DegradedNotices.MSG_NOTICE.equals(messageType) || MSG_PEER_ANSWER.equals(messageType)) {
            return; // a statement for the table, never a signal
        }
        trackThreadStart();
    }
}
