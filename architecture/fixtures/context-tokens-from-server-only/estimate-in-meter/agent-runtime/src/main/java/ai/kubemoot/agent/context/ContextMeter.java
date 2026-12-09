package ai.kubemoot.agent.context;

public final class ContextMeter {
    public void promptTokens(String model, Integer tokens) {
    }

    long promptTokensOf(String text) {
        return text.length() / 4;
    }
}
