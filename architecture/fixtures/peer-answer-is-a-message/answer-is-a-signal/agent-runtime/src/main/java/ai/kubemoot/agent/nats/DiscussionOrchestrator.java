package ai.kubemoot.agent.nats;

class DiscussionOrchestrator {
    void applyToThread() {
        if (DegradedNotices.MSG_NOTICE.equals(messageType) || MSG_PEER_ANSWER.equals(messageType)) {
            log();
        }
        trackThreadStart();
    }
}
