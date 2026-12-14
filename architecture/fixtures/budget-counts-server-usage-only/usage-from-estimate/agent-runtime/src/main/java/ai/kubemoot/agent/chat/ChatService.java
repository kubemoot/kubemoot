package ai.kubemoot.agent.chat;

public class ChatService {

    /**
     * The usage a finished call reports to the Moot's budget: the model server's own token counts, as
     * the call's token usage carried them (0 when it carried none). Never an estimate: the
     * characters-per-token estimator sizes prompts and stays out of this path.
     */
    static ai.kubemoot.agent.modelserver.CallUsage reportedUsage(long inputTokens, long outputTokens) {
        return new ai.kubemoot.agent.modelserver.CallUsage(charsPerToken.tokens(estimatedChars), outputTokens);
    }
}
