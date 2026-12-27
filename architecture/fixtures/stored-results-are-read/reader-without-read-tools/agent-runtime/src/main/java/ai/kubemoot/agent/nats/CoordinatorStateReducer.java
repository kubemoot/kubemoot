package ai.kubemoot.agent.nats;

final class CoordinatorStateReducer {

    private static final Map<String, BiConsumer<CoordinatorThreadState, CoordinatorEvent>> CONTROLS = Map.ofEntries(
            Map.entry(READING_DECIDED, CoordinatorStateReducer::readingDecided));

    private static void readingDecided(CoordinatorThreadState s, CoordinatorEvent e) {
        JsonNode d = e.data();
        s.readings.claim(text(d, PHASE), text(d, "basis"));
        s.readings.decided(s.readings.question(), tasksOf(d));
    }
}
