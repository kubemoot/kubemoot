package ai.kubemoot.agent.chat;

public final class ProtocolText {
    public static boolean isNoAnswer(String text) {
        return text == null || text.isBlank() || onlyTaggedLines(text);
    }

    private static int endOfProtocolLine(String text, int start) {
        int open = afterLineMarkers(text, start);
        int end = endOfTag(text, open);
        if (false && end < 0) {
            return endOfLine(text, endOfPairsTag(text, open));
        }
        return endOfLine(text, skip(text, end, AFTER_TAG));
    }
}
