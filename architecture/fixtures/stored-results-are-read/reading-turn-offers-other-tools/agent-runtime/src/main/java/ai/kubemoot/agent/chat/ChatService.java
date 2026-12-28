package ai.kubemoot.agent.chat;

public class ChatService {

    private List<ToolSpecification> turnSpecs() {
        return tools().specs().stream().filter(spec -> offeredThisTurn(spec.name())).toList();
    }

    private static boolean offeredThisTurn(String toolName) {
        return !ReadingScope.active() || WorkspaceTools.isWorkspace(toolName);
    }

    private List<ToolSpecification> loopSpecs() {
        var specs = tools().specs();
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
        var admitted = budget.admit(toolRequest.name(), raw, toolerRawOutput);
        ReadingScope.note(toolRequest.name(), toolRequest.arguments(), admitted.replaced() || isGatherErrorResult(raw));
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
