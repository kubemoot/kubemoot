package ai.kubemoot.agent.nats;

final class ManifestText {

    static String answer(String raw, ThreadLabels.Speakers speakers) {
        String cleaned = raw;
        cleaned = FencedBlocks.removeOutside(UnreadResults.line(), cleaned);
        return cleaned;
    }
}
