package ai.kubemoot.agent.chat;

import ai.kubemoot.agent.prompt.PromptFiles;
import java.nio.charset.StandardCharsets;
import java.util.Map;

/**
 * What a tooler's model sees in place of a tool result too large for its context
 * window. The model judges from the view whether the call returned what it asked for,
 * and then says what the view shows or asks a tool for less. The stand-in is
 * built in code from the result alone: the tool name, that the full result is not shown,
 * where it is stored and that it was not posted, its size, and a bounded view to judge it by: a {@link TablePreview} of a table
 * (every row, by its leading columns), else its first lines.
 */
final class ToolResultStandIn {

    /** Most lines of the result shown. */
    static final int HEAD_LINES = 20;

    /** Most characters of the result shown, so a single very long line cannot fill the window. */
    static final int HEAD_CHARS = 1_500;

    /** Text every stand-in contains, which tells one apart from a real tool result. */
    static final String FILE = "tool-result-standin.md";

    /** The section of {@link #FILE} that holds the words every stand-in contains; the file is the one source of them. */
    private static final String MARKER_SECTION = "marker";

    /** Extra characters counted for each digit in a stand-in; see {@link TokenDensity}. */
    static final int DIGIT_EXTRA = TokenDensity.DIGIT_EXTRA;

    /** Extra characters counted for each punctuation or quote character in a stand-in. */
    static final int SYMBOL_EXTRA = TokenDensity.SYMBOL_EXTRA;

    private ToolResultStandIn() {}

    /** True when {@code text} is a stand-in built by {@link #of}. */
    static boolean isStandIn(String text) {
        return text != null && text.contains(marker());
    }

    /** The words every stand-in contains, as the prompt file gives them. */
    static String marker() {
        return PromptFiles.section(FILE, MARKER_SECTION);
    }

    /**
     * Characters to add to a stand-in's length when estimating its tokens. Its head is numeric
     * JSON, which tokenizes far denser than prose, so each digit counts {@link #DIGIT_EXTRA} more
     * and each other non-letter, non-space character {@link #SYMBOL_EXTRA} more. Letters and
     * spaces count once; the count depends only on the text. Zero for anything that is not a stand-in.
     */
    static long extraChars(String text) {
        return isStandIn(text) ? TokenDensity.extraChars(text) : 0;
    }

    /** The stand-in for {@code result} of {@code toolName}, with the head of the result. */
    static String of(String toolName, String result) {
        return of(toolName, result, true);
    }

    /**
     * The stand-in for {@code result} of {@code toolName}. Without {@code withHead} it is the
     * one-line summary only (tool, size, stop advice), for a window short of room.
     */
    static String of(String toolName, String result, boolean withHead) {
        return of(toolName, result, withHead, null);
    }

    /**
     * As {@link #of(String, String, boolean)}; when {@code artifactKey} is not null the stand-in
     * names the workspace object that holds this call's result.
     */
    static String of(String toolName, String result, boolean withHead, String artifactKey) {
        return of(toolName, result, withHead, artifactKey, false);
    }

    /** As above; {@code posted} is true when the stored result is posted in the discussion whole. */
    static String of(String toolName, String result, boolean withHead, String artifactKey, boolean posted) {
        String text = result == null ? "" : result;
        StringBuilder out = new StringBuilder();
        out.append(PromptFiles.renderHolding(FILE, "header", "${marker}", Map.of("tool", toolName, MARKER_SECTION, marker()))).append('\n');
        out.append(size(text)).append('\n');
        if (artifactKey != null) {
            out.append(PromptFiles.render(FILE, "stored", Map.of("key", artifactKey))).append('\n');
            appendNotPosted(out, posted);
        }
        if (withHead) {
            appendView(out, text);
        }
        out.append(PromptFiles.section(FILE, "advice"));
        return out.toString();
    }

    private static void appendNotPosted(StringBuilder out, boolean posted) {
        if (!posted) {
            out.append(PromptFiles.section(FILE, "not-posted")).append('\n');
        }
    }

    private static String size(String text) {
        Map<String, String> values = new java.util.HashMap<>();
        values.put("bytes", String.valueOf(text.getBytes(StandardCharsets.UTF_8).length));
        values.put("lines", String.valueOf(lineCount(text)));
        int items = itemCount(text);
        if (items < 0) {
            return PromptFiles.render(FILE, "size", values);
        }
        values.put("items", String.valueOf(items));
        return PromptFiles.render(FILE, "size-items", values);
    }

    /** A table is shown by its leading columns for every row; anything else by its first lines. */
    private static void appendView(StringBuilder out, String text) {
        String table = TablePreview.of(text);
        if (table != null) {
            out.append(tablePreview(table)).append('\n');
        } else {
            out.append(PromptFiles.render(FILE, "head", Map.of("lines", String.valueOf(HEAD_LINES),
                    "chars", String.valueOf(HEAD_CHARS)))).append('\n').append(head(text)).append('\n');
        }
    }

    /** The words that introduce the preview of a table. */
    static String tablePreview(String table) {
        return PromptFiles.render(FILE, "table-preview", Map.of("table", table));
    }

    /** The first {@link #HEAD_LINES} lines of {@code text}, at most {@link #HEAD_CHARS} characters. */
    static String head(String text) {
        int end = 0;
        for (int lines = 0; lines < HEAD_LINES && end < text.length(); lines++) {
            int nl = text.indexOf('\n', end);
            end = nl < 0 ? text.length() : nl + 1;
        }
        String head = text.substring(0, Math.min(end, text.length()));
        if (head.length() > HEAD_CHARS) {
            head = head.substring(0, HEAD_CHARS);
        }
        return head.stripTrailing();
    }

    /** Number of lines in {@code text}: zero when empty, and a last line without a newline counts. */
    static int lineCount(String text) {
        if (text.isEmpty()) {
            return 0;
        }
        int lines = 1;
        for (int i = text.indexOf('\n'); i >= 0 && i < text.length() - 1; i = text.indexOf('\n', i + 1)) {
            lines++;
        }
        return lines;
    }

    /**
     * The number of items when {@code text} is a JSON array, or a JSON object with an
     * {@code items} array (the shape of a Kubernetes list); -1 for anything else.
     */
    static int itemCount(String text) {
        return ToolResultShape.of(text).rows();
    }
}
