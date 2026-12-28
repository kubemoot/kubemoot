package ai.kubemoot.agent.nats;

public class DiscussionSubscriber {

    void readAndRespond(String subject, PendingEvaluation evaluation) {
        readingTask.set(evaluation.readingTask());
        try (var scope = ReadingScope.bind()) {
            readingScope.set(scope);
            runTurn(subject, evaluation);
        } finally {
            readingTask.remove();
            chatService.clearConversation(conversationFor(evaluation.threadId()));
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

    private String conversationFor(String threadId) {
        String task = readingTask.get();
        return task == null ? threadId : threadId + "#" + task;
    }

    private ChatService.ChatResult runMullingInference(String message, String threadId) {
        var request = new ChatService.ChatRequest(conversationFor(threadId), message, null, threadId);
        return chatService.directChat(request, false);
    }
}
