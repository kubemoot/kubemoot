package ai.kubemoot.agent.nats;

final class ManifestText {

    static String answer(String raw, ThreadLabels.Speakers speakers) {
        String cleaned = raw;
        cleaned = FencedBlocks.removeOutside(UnreadResults.line(), cleaned);
        cleaned = FencedBlocks.removeOutside(ReadingDecision.MARKER_LINE, cleaned);
        return cleaned;
    }
}
