package ai.kubemoot.agent.nats;

import java.util.TreeMap;
import java.util.regex.Matcher;
import java.util.regex.Pattern;

/**
 * The fenced code blocks of a markdown text, so that what an answer quotes in one is left alone. A
 * block opens with a line of three or more backticks or tildes and closes with a line of at least as
 * many of the same; one that is never closed runs to the end of the text.
 */
final class FencedBlocks {

    private static final Pattern FENCE = Pattern.compile("(?m)^[ \\t]*+(```++|~~~++)([^\\r\\n]*+)");

    private FencedBlocks() {}

    /** {@code text} without the matches of {@code pattern} that start outside every fenced block. */
    static String removeOutside(Pattern pattern, String text) {
        var blocks = blocksOf(text);
        return pattern.matcher(text).replaceAll(match -> {
            var block = blocks.floorEntry(match.start());
            boolean fenced = block != null && match.start() < block.getValue();
            return fenced ? Matcher.quoteReplacement(match.group()) : "";
        });
    }

    /** Each block's start and end. */
    private static TreeMap<Integer, Integer> blocksOf(String text) {
        var blocks = new TreeMap<Integer, Integer>();
        Matcher fence = FENCE.matcher(text);
        String opener = null;
        int start = 0;
        while (fence.find()) {
            if (opener == null) {
                if (!opens(fence)) {
                    continue;
                }
                opener = fence.group(1);
                start = fence.start();
            } else if (closes(fence, opener)) {
                blocks.put(start, fence.end());
                opener = null;
            }
        }
        if (opener != null) {
            blocks.put(start, text.length());
        }
        return blocks;
    }

    /** A marker with at most an info string: one repeated on the same line is inline code, not a block. */
    private static boolean opens(Matcher fence) {
        return fence.group(2).indexOf(fence.group(1).charAt(0)) < 0;
    }

    private static boolean closes(Matcher fence, String opener) {
        return fence.group(1).startsWith(opener) && fence.group(2).isBlank();
    }
}
