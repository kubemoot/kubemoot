package ai.kubemoot.agent.chat;

class ChatService {

    private void executeToolCall(ToolExecutionRequest toolRequest, ToolLoopState state) {
        String raw = executor == null ? unknownTool(toolRequest) : storedForRecheck(toolRequest, state).orElseGet(() -> tracedToolCall(executor, toolRequest));
        storeCall(state, toolRequest, raw);
    }

    private Optional<String> storedForRecheck(ToolExecutionRequest request, ToolLoopState state) {
        if (!RecheckScope.active() || state.ledger == null) {
            return Optional.empty();
        }
        return state.ledger.storedResult(request.name(), request.arguments());
    }
}

// storedResult is keyed by the tool and its exact arguments: other arguments are a miss and the tool runs.
