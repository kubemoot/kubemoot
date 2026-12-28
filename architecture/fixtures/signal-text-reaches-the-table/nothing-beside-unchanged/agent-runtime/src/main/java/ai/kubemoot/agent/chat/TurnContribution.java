package ai.kubemoot.agent.chat;

import java.util.List;
import java.util.regex.Pattern;

/**
 * What a turn's contribution holds when the agent wrote beside its signal call: that text, then the
 * closing reply. A repeat of one in the other is posted once. Only an exact or whole repeat, with
 * white space, reasoning blocks and the runtime's markers set aside, counts as a repeat.
 */
public final class TurnContribution {

    /** A reasoning model's closed reasoning block. */
    static final Pattern THINK_BLOCK = Pattern.compile("(?is)<think>.*?</think>");

    private static final String THINK_OPEN = "<think>";
    private static final Pattern SPACE_RUNS = Pattern.compile("\\s++");

    private TurnContribution() {}

    /**
     * The text of a reply that calls the signal tool, ready to be carried: without reasoning, and
     * with the runtime's line markers made harmless. Empty when the reply holds nothing to carry.
     */
    static String carried(String reply) {
        if (reply == null) {
            return "";
        }
        String said = THINK_BLOCK.matcher(reply).replaceAll("").strip();
        // a reasoning block that never closed: the reply ended before the text began
        return said.regionMatches(true, 0, THINK_OPEN, 0, THINK_OPEN.length()) ? "" : defused(said);
    }

    /** The carried texts of a turn's signal replies, in order, each said once. */
    static String beside(List<String> pieces) {
        return pieces.stream().reduce("", TurnContribution::join);
    }

    /**
     * {@code beside} followed by {@code closing}. With nothing beside, the closing reply exactly as
     * it is; when one holds the whole of the other, only the holder.
     */
    public static String join(String beside, String closing) {
        String last = closing == null ? "" : closing;
        if (beside == null || beside.isEmpty()) {
            return last.strip();
        }
        String first = comparable(beside);
        String second = comparable(last);
        if (first.contains(second)) {
            return beside;
        }
        return second.contains(first) ? last : beside + "\n\n" + last.strip();
    }

    /** {@code beside}, or empty when {@code said}, already posted ahead of it, holds the whole of it. */
    public static String unsaid(String beside, String said) {
        if (beside == null || beside.isEmpty() || comparable(said).contains(comparable(beside))) {
            return "";
        }
        return beside;
    }

    private static String comparable(String text) {
        String said = text == null ? "" : THINK_BLOCK.matcher(text).replaceAll(" ");
        return SPACE_RUNS.matcher(defused(said)).replaceAll(" ").strip();
    }

    private static String defused(String text) {
        return CallManifest.defuseMarkers(text)
                .replace(CallManifest.NO_CALL_PREFIX, "(" + CallManifest.NO_CALL_PREFIX.substring(1));
    }
}
