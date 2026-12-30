package ai.kubemoot.agent.chat;

public final class ProtocolText {
    public static boolean isNoAnswer(String text) {
        return text == null || text.isBlank() || onlyTaggedLines(text);
    }

    private static int endOfProtocolLine(String text, int start) {
        int end = endOfTag(text, start);
        return end < 0 ? endOfPairsTag(text, start) : end;
    }
}
