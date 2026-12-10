package ai.kubemoot.agent.nats;

class DiscussionOrchestrator {

    static List<String> namedDomains(String messageType, JsonNode msg, boolean answering) {
        var named = new ArrayList<String>();
        boolean raisesDoubt = !answering
                && (MSG_CONCERN.equals(messageType) || SignalVerdicts.MSG_QUESTION.equals(messageType));
        JsonNode meta = msg == null ? null : msg.path(FIELD_METADATA);
        if (raisesDoubt && isConcern(messageType, meta) && !namesClaim(meta)) {
            return named;
        }
        return named;
    }

    static boolean namesClaim(JsonNode meta) {
        return meta != null && !meta.path(SignalVerdicts.FIELD_CLAIM).asText("").isBlank()
                && !meta.path(SignalVerdicts.FIELD_EVIDENCE).asText("").isBlank();
    }
}
