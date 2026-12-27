package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.chat.CallManifest;
import java.util.ArrayList;
import java.util.List;
import java.util.Optional;
import java.util.regex.Pattern;

/**
 * Removes what the runtime itself writes into an agent's transcript from a text: the internal lines
 * of the file descriptions, the thread labels and the delimiter lines of the blocks it shows the
 * synthesizer. Every marker comes from the code that writes it. There are two readings. An agent's
 * contribution ({@link #strip}, {@link #forReader}) holds lines the runtime appended to it. The synthesizer is shown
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
        // The result blocks go first, so their data cannot open a code block over the lines after them.
        for (Pattern block : CallManifest.resultBlocks()) {
            cleaned = FencedBlocks.removeOutside(block, cleaned);
        }
        for (Pattern marker : markers(CallManifest.wholeFooterLine(), Optional.of(speakers))) {
            cleaned = FencedBlocks.removeOutside(marker, cleaned);
        }
        cleaned = FencedBlocks.removeOutside(UnreadResults.line(), cleaned);
        cleaned = FencedBlocks.removeOutside(ReadingDecision.MARKER_LINE, cleaned);
        if (cleaned.equals(raw)) {
            return raw;
        }
        return cleaned.codePoints().anyMatch(Character::isLetterOrDigit) ? trimmed(cleaned) : "";
    }

    /**
     * What the runtime writes, in the order it is taken out: the header and closing lines, then what
     * a reader of an agent's words loses too. With {@code speakers}, also their labels and the block
     * delimiters.
     */
    private static List<Pattern> markers(Pattern footer, Optional<ThreadLabels.Speakers> speakers) {
        var markers = new ArrayList<>(List.of(CallManifest.HEADER_LINE, footer));
        markers.addAll(CallManifest.resultBlocks());
        markers.addAll(List.of(CallManifest.UNSTORED_CALL_LINE, CallManifest.NOT_STORED_LINE,
                CallManifest.CALL_LINE, CallManifest.NO_CALL_LINE));
        speakers.ifPresent(named -> markers.addAll(List.of(ThreadLabels.pattern(named), DELIMITERS)));
        return markers;
    }

    /** {@code text} without its leading blank lines and trailing space; the first line keeps its indent. */
    private static String trimmed(String text) {
        int first = text.length() - text.stripLeading().length();
        return text.substring(text.lastIndexOf('\n', first) + 1).stripTrailing();
    }

    /**
     * A contribution {@code text} without the manifest's header and closing lines and, when
     * {@code withCalls}, its call lines, not-stored lines and result blocks too.
     */
    static String strip(String text, boolean withCalls) {
        if (!withCalls) {
            return removeAll(List.of(CallManifest.HEADER_LINE, CallManifest.footerLine()), text);
        }
        return removeAll(markers(CallManifest.footerLine(), Optional.empty()), text);
    }

    /**
     * A contribution {@code text} as a person is shown it: without everything {@link #strip} takes
     * out with the calls, and without the labels of {@code speakers} and the block delimiters.
     */
    static String forReader(String text, ThreadLabels.Speakers speakers) {
        return removeAll(markers(CallManifest.footerLine(), Optional.of(speakers)), text);
    }

    private static String removeAll(List<Pattern> patterns, String text) {
        String out = text;
        for (Pattern pattern : patterns) {
            out = pattern.matcher(out).replaceAll("");
        }
        return out;
    }
}
