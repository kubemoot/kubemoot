package ai.kubemoot.agent.chat;

public final class ProtocolText {
    public static boolean isNoAnswer(String text) {
        return text == null || text.isBlank() || onlyTaggedLines(text);
    }
}
