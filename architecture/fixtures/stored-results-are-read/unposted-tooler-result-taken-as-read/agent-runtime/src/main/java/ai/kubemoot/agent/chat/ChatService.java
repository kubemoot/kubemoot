package ai.kubemoot.agent.chat;

public class ChatService {

    private List<ToolSpecification> turnSpecs() {
        return tools().specs().stream().filter(spec -> offeredThisTurn(spec.name())).toList();
    }

    private static boolean offeredThisTurn(String toolName) {
        return !ReadingScope.active() || WorkspaceTools.isWorkspace(toolName);
    }

    private List<ToolSpecification> loopSpecs() {
        var specs = turnSpecs();
        return specs;
    }

    public ChatResult directChat(ChatRequest request, boolean skipRag) {
        boolean toolerRawOutput = contributesRawOutput();
        return directLlmCall(request, skipRag, toolerRawOutput);
    }

    boolean contributesRawOutput() {
        return "tooler".equals(properties.discuss().role()) && !ReadingScope.active();
    }

    private void executeToolCall(ToolExecutionRequest toolRequest, ToolLoopState state, boolean toolerRawOutput) {
        var executor = findExecutor(toolRequest.name());
        String raw = executor == null
                ? ToolResultBudget.errorJson("Unknown tool: " + toolRequest.name())
                : tracedToolCall(executor, toolRequest);
        String artifactKey = storeCall(state, toolRequest, raw);
        boolean posted = isPosted(state, artifactKey);
        var admitted = budget.admit(toolRequest.name(), raw, toolerRawOutput, artifactKey, posted);
        ReadingScope.note(toolRequest.name(), toolRequest.arguments(), admitted.replaced() || isGatherErrorResult(raw));
        // Only a tooler's results are kept for the crew; another agent reports what it read.
        if (admitted.replaced()) {
            noteUnread(state, toolRequest.name(), toolerRawOutput, artifactKey, raw);
        }
    }

    /** True when the discussion holds the result stored under {@code artifactKey} whole. */
    private static boolean isPosted(ToolLoopState state, String artifactKey) {
        return artifactKey != null && state.ledger.posted(artifactKey);
    }

    /** True when the result is stored under {@code artifactKey} and only there. */
    private static boolean isUnpostedStore(ToolLoopState state, String artifactKey) {
        return artifactKey != null && !isPosted(state, artifactKey);
    }

    private static void noteUnread(ToolLoopState state, String toolName, boolean keptForTheCrew,
                                   String artifactKey, String raw) {
        if (!keptForTheCrew || !isUnpostedStore(state, artifactKey)) {
            return;
        }
        if (WorkspaceTools.readsData(toolName) || isGatherErrorResult(raw)) {
            return;
        }
        state.unread.add(new UnreadResult(state.ledger.shortKey(artifactKey), toolName,
                raw.getBytes(StandardCharsets.UTF_8).length, ToolResultShape.of(raw).rows()));
    }

    private ToolExecutor findExecutor(String toolName) {
        if (!offeredThisTurn(toolName)) {
            return null;
        }
        for (var entry : tools().executors().entrySet()) {
            if (entry.getKey().name().equals(toolName)) {
                return entry.getValue();
            }
        }
        return null;
    }

    ToolLoopResult callWithToolLoop(List<ChatMessage> messages) {
        ToolLoopState state = new ToolLoopState(messages);
        return toolLoop(state);
    }
}
