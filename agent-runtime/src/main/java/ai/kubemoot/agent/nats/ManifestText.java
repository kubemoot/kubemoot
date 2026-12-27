package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.chat.CallManifest;
import java.util.ArrayList;
import java.util.List;
import java.util.regex.Pattern;

/**
 * Removes what the runtime itself writes into an agent's transcript from a text: the internal lines
 * of the file descriptions, the thread labels and the delimiter lines of the blocks it shows the
 * synthesizer. Every marker comes from the code that writes it. There are two readings. An agent's
 * contribution ({@link #strip}) holds lines the runtime appended to it. The synthesizer is shown
 * them without the header and the closing line, which speak to an agent that can read files, and a
 * reader of its own words loses the call lines, result blocks and labels too. An answer the
 * coordinator's model wrote ({@link #answer}) holds such a line only as a copy, so there the closing
 * line must be whole and nothing that starts inside a fenced code block is removed.
 */
final class ManifestText {

    /** The whole opening and closing lines of the stored-result and checked-claims blocks; their content stays. */
    private static final Pattern DELIMITERS = Pattern.compile("(?m)^(?:"
            + Pattern.quote(StoredResults.OPEN) + "key=[^\\]\\n]*+\\]|" + Pattern.quote(StoredResults.CLOSE) + "|"
            + Pattern.quote(SourcedClaims.CHECKED_OPEN) + "|" + Pattern.quote(SourcedClaims.CHECKED_CLOSE)
            + ")$\\n?");

    private ManifestText() {}

    /**
     * The user-facing form of an answer: {@code raw} without the runtime's lines and labels. A text
     * that holds none of them is returned as it is. Empty for null or blank, and when removing the
     * runtime's lines left nothing with a letter or a digit.
     */
    static String answer(String raw, ThreadLabels.Speakers speakers) {
        if (raw == null || raw.isBlank()) {
            return "";
        }
        String cleaned = raw;
        for (Pattern pattern : answerPatterns(speakers)) {
            cleaned = FencedBlocks.removeOutside(pattern, cleaned);
        }
        if (cleaned.equals(raw)) {
            return raw;
        }
        return cleaned.codePoints().anyMatch(Character::isLetterOrDigit) ? trimmed(cleaned) : "";
    }

    /** What an answer loses, the result blocks first so their data cannot open a code block. */
    private static List<Pattern> answerPatterns(ThreadLabels.Speakers speakers) {
        var patterns = new ArrayList<>(CallManifest.resultBlocks());
        patterns.addAll(List.of(CallManifest.HEADER_LINE, CallManifest.wholeFooterLine(),
                CallManifest.UNSTORED_CALL_LINE, CallManifest.NOT_STORED_LINE, CallManifest.CALL_LINE,
                CallManifest.NO_CALL_LINE, ThreadLabels.pattern(speakers), DELIMITERS));
        return patterns;
    }

    /** {@code text} without its leading blank lines and trailing space; the first line keeps its indent. */
    private static String trimmed(String text) {
        int first = text.length() - text.stripLeading().length();
        return text.substring(text.lastIndexOf('\n', first) + 1).stripTrailing();
    }

    /** {@link #strip(String, boolean, ThreadLabels.Speakers)} for a text of no known thread. */
    static String strip(String text, boolean withCalls) {
        return strip(text, withCalls, ThreadLabels.Speakers.NONE);
    }

    /**
     * A contribution {@code text} without the manifest's header and closing lines and, when
     * {@code withCalls}, its call lines, not-stored lines, result blocks, the labels of
     * {@code speakers} and the block delimiters too.
     */
    static String strip(String text, boolean withCalls, ThreadLabels.Speakers speakers) {
        String out = CallManifest.footerLine().matcher(CallManifest.HEADER_LINE.matcher(text).replaceAll(""))
                .replaceAll("");
        if (!withCalls) {
            return out;
        }
        String labelled = ThreadLabels.pattern(speakers).matcher(withoutCalls(out)).replaceAll("");
        return DELIMITERS.matcher(labelled).replaceAll("");
    }

    private static String withoutCalls(String text) {
        String noBlocks = CallManifest.withoutResultBlocks(text);
        String noUnstored = CallManifest.UNSTORED_CALL_LINE.matcher(noBlocks).replaceAll("");
        String noCalls = CallManifest.CALL_LINE.matcher(
                CallManifest.NOT_STORED_LINE.matcher(noUnstored).replaceAll("")).replaceAll("");
        return CallManifest.NO_CALL_LINE.matcher(noCalls).replaceAll("");
    }
}
