package ai.kubemoot.agent.chat;

import java.util.List;
import java.util.stream.Collectors;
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
    /** Line terminators a multiline pattern honors and a split on newlines does not. */
    private static final Pattern OTHER_LINE_ENDS = Pattern.compile("[\\u0085\\u2028\\u2029]");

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
            return last;
        }
        if (holds(beside, last)) {
            return beside;
        }
        return holds(last, beside) ? last : beside + "\n\n" + last.strip();
    }

    /**
     * {@code first}, then {@code then} unless {@code first} holds it. {@code first} always opens the result,
     * so a length limit cuts what follows and never the opening.
     */
    public static String leading(String first, String then) {
        String extra = unsaid(then, first);
        if (first == null || first.isEmpty()) {
            return extra;
        }
        return extra.isEmpty() ? first : first + "\n\n" + extra;
    }

    /** {@code beside}, or empty when {@code said}, already posted ahead of it, holds the whole of it. */
    public static String unsaid(String beside, String said) {
        if (beside == null || beside.isEmpty() || holds(said, beside)) {
            return "";
        }
        return beside;
    }

    /** True when the two texts are the same but for white space, reasoning and markers. */
    static boolean sameText(String one, String other) {
        return flat(lines(one)).equals(flat(lines(other)));
    }

    /**
     * True when {@code inner} adds nothing to {@code outer}: the same text, or a whole run of its lines.
     * A part of a line is not a repeat.
     */
    private static boolean holds(String outer, String inner) {
        String all = lines(outer);
        String part = lines(inner);
        return part.isEmpty() || flat(all).equals(flat(part)) || ("\n" + all + "\n").contains("\n" + part + "\n");
    }

    /** The text's lines that hold anything, each with its runs of white space folded to one space. */
    private static String lines(String text) {
        String said = text == null ? "" : THINK_BLOCK.matcher(text).replaceAll(" ");
        return defused(said).lines()
                .map(line -> SPACE_RUNS.matcher(line).replaceAll(" ").strip())
                .filter(line -> !line.isEmpty())
                .collect(Collectors.joining("\n"));
    }

    private static String flat(String lines) {
        return lines.replace('\n', ' ');
    }

    /**
     * The one sanitizer for an agent's words on their way to the table: no line of them can pose as one
     * the runtime writes.
     */
    public static String defused(String text) {
        return CallManifest.defuseMarkers(OTHER_LINE_ENDS.matcher(text).replaceAll("\n"))
                .replace(CallManifest.NO_CALL_PREFIX, "(" + CallManifest.NO_CALL_PREFIX.substring(1));
    }
}
