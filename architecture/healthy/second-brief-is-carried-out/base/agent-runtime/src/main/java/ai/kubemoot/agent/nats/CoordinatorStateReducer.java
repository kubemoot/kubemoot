package ai.kubemoot.agent.nats;

final class CoordinatorStateReducer {

    private static final Map<String, BiConsumer<CoordinatorThreadState, CoordinatorEvent>> HANDLERS = Map.ofEntries(
            Map.entry(SETTLED, CoordinatorStateReducer::settled),
            Map.entry(BRIEFED_AGAIN, CoordinatorStateReducer::briefedAgain));

    private static void briefedAgain(CoordinatorThreadState s, CoordinatorEvent e) {
        JsonNode d = e.data();
        s.secondBrief.claim(SecondBriefState.read(d.path(ASKS)), 0, 0);
    }
}
