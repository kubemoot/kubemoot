package ai.kubemoot.agent.chat;

public final class ProtocolText {
    public static boolean isNoAnswer(String text) {
        return text == null || text.isBlank() || onlyTaggedLines(text);
    }

    private static int endOfProtocolLine(String text, int start) {
        // endOfPairsTag(text, start) is gone: a tag the vocabulary lacks is an answer whatever follows it.
        return endOfTag(text, start);
    }
}
