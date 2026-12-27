package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.chat.CallManifest;
import java.util.regex.Pattern;

/**
 * Removes what the runtime itself writes into an agent's transcript from a text: the internal lines
 * of the file descriptions, the thread labels and the delimiter lines of the blocks it shows the
 * synthesizer. The synthesizer is shown the descriptions without the header and the closing line,
 * which speak to an agent that can read files, and with the results the agents posted; the
 * user-facing answer loses the call lines, the result blocks, the labels and the delimiters too, so
 * no internal key reaches it. Every marker comes from the code that writes it.
 */
final class ManifestText {

    /** The opening and closing lines of the stored-result and checked-claims blocks; their content stays. */
    private static final Pattern DELIMITERS = Pattern.compile(
            Pattern.quote(StoredResults.OPEN) + "key=[^\\]]*+\\]\\n?|(?:"
                    + Pattern.quote(StoredResults.CLOSE) + "|" + Pattern.quote(SourcedClaims.CHECKED_OPEN) + "|"
                    + Pattern.quote(SourcedClaims.CHECKED_CLOSE) + ")\\n?");

    private ManifestText() {}

    /**
     * The user-facing form of an answer: {@code raw} without the runtime's lines and labels, or an
     * empty string when nothing with a letter or a digit is left (also for null). A text that holds
     * none of the runtime's markers is returned as it is.
     */
    static String answer(String raw) {
        if (raw == null) {
            return "";
        }
        String cleaned = strip(raw, true);
        if (cleaned.codePoints().noneMatch(Character::isLetterOrDigit)) {
            return "";
        }
        return cleaned.equals(raw) ? raw : cleaned.strip();
    }

    /**
     * {@code text} without the manifest's header and closing lines and, when {@code withCalls}, its
     * call lines, not-stored lines, result blocks, thread labels and block delimiters too.
     */
    static String strip(String text, boolean withCalls) {
        String out = CallManifest.footerLine().matcher(CallManifest.HEADER_LINE.matcher(text).replaceAll(""))
                .replaceAll("");
        return withCalls ? DELIMITERS.matcher(ThreadLabels.remove(withoutCalls(out))).replaceAll("") : out;
    }

    private static String withoutCalls(String text) {
        String noBlocks = CallManifest.withoutResultBlocks(text);
        String noUnstored = CallManifest.UNSTORED_CALL_LINE.matcher(noBlocks).replaceAll("");
        String noCalls = CallManifest.CALL_LINE.matcher(
                CallManifest.NOT_STORED_LINE.matcher(noUnstored).replaceAll("")).replaceAll("");
        return CallManifest.NO_CALL_LINE.matcher(noCalls).replaceAll("");
    }
}
