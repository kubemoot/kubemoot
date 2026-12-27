package ai.kubemoot.agent.nats;

public class DiscussionSubscriber {

    void readAndRespond(String subject, PendingEvaluation evaluation) {
        readingTask.set(evaluation.readingTask());
        try (var scope = ReadingScope.bind()) {
            readingScope.set(scope);
            runTurn(subject, evaluation);
        } finally {
            readingScope.remove();
        }
    }

    private void nameReading(String signal, Map<String, Object> metadata) {
        var scope = readingScope.get();
        if (scope != null && TurnSignals.endsRun(signal)) {
            metadata.put(ReadingRound.FIELD_READING, readingTask.get());
            metadata.put(ReadingRound.FIELD_READ_KEYS, List.copyOf(scope.keys()));
        }
    }
}
