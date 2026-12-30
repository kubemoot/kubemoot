package ai.kubemoot.agent.chat;

/**
 * The one definition of a table-protocol line and of text that is no answer.
 *
 * <p>A table-protocol line is a square-bracketed tag whose uppercase name belongs to the table's own
 * vocabulary ({@link ProtocolVocabulary}), then optionally {@code from <name>} or {@code key=value}
 * pairs (a value may hold brackets, spaces and punctuation), then the closing bracket, optionally
 * followed on the same line by a JSON object (which runs to its closing brace, or to the end of the
 * text when the model never closed it). Markdown around it (a list or heading marker, emphasis
 * marks, backticks, trailing punctuation) does not change what it is.
 *
 * <p>A text is no answer when it is empty, only white space, or holds only such lines. The lines
 * that open and close a fenced code block count for nothing. A tag inside prose, a citation
 * ({@code [1]}), a markdown link and any bracketed word outside the vocabulary are part of an answer.
 *
 * <p>The scan is one pass over the text: no regular expression, so no backtracking.
 */
public final class ProtocolText {

    private static final String[] NAMED_TAILS = {" from ", " of "};
    /** The one tag the runtime writes with free text after a colon: the label of another crew's answer. */
    private static final String PEER_ANSWER_TAG = "ANSWER FROM ANOTHER CREW";
    private static final String LINE_MARKERS = "*_`#-+> \t";
    private static final String AFTER_TAG = "*_`.,;:!?- \t\r";

    private ProtocolText() {}

    /** True when {@code text} is null, blank, or holds only table-protocol lines. */
    public static boolean isNoAnswer(String text) {
        if (text == null) {
            return true;
        }
        String body = withoutFenceLines(text);
        int at = skipWhitespace(body, 0);
        while (at < body.length()) {
            int next = endOfProtocolLine(body, at);
            if (next < 0) {
                return false;
            }
            at = skipWhitespace(body, next);
        }
        return true;
    }

    /** The text without the lines that open or close a fenced code block. */
    private static String withoutFenceLines(String text) {
        var out = new StringBuilder(text.length());
        text.lines().filter(line -> !isFenceLine(line)).forEach(line -> out.append(line).append('\n'));
        return out.toString();
    }

    private static boolean isFenceLine(String line) {
        String trimmed = line.strip();
        for (String fence : new String[] {"```", "~~~"}) {
            if (trimmed.startsWith(fence)) {
                String info = trimmed.substring(fence.length());
                return info.indexOf('[') < 0 && !info.contains(fence);
            }
        }
        return false;
    }

    /** The index after the protocol line (with its JSON object) that starts at {@code start}, or -1 when none does. */
    private static int endOfProtocolLine(String text, int start) {
        int end = endOfTag(text, afterLineMarkers(text, start));
        if (end < 0) {
            return -1;
        }
        int afterTag = skip(text, end, AFTER_TAG);
        if (afterTag < text.length() && text.charAt(afterTag) == '{') {
            afterTag = skip(text, endOfJson(text, afterTag), AFTER_TAG);
        }
        return afterTag >= text.length() || text.charAt(afterTag) == '\n' ? afterTag : -1;
    }

    /** The index after the markdown that may open a line: list, heading and emphasis marks, or a list number. */
    private static int afterLineMarkers(String text, int start) {
        int at = skip(text, start, LINE_MARKERS);
        int digits = at;
        while (digits < text.length() && isDigit(text.charAt(digits))) {
            digits++;
        }
        boolean numbered = digits > at && digits + 1 < text.length()
                && ".)".indexOf(text.charAt(digits)) >= 0 && text.charAt(digits + 1) == ' ';
        return numbered ? skip(text, digits + 1, LINE_MARKERS) : at;
    }

    private static int skip(String text, int from, String characters) {
        int at = from;
        while (at < text.length() && characters.indexOf(text.charAt(at)) >= 0) {
            at++;
        }
        return at;
    }

    /** The index after the closing bracket of the tag that starts at {@code start}, or -1 when it is no tag. */
    private static int endOfTag(String text, int start) {
        if (start >= text.length() || text.charAt(start) != '[') {
            return -1;
        }
        int at = endOfTagName(text, start + 1);
        if (at < 0 || at >= text.length() || !ProtocolVocabulary.names(text.substring(start + 1, at))) {
            return -1;
        }
        if (text.charAt(at) == ']') {
            return at + 1;
        }
        boolean peerLabel = text.startsWith(": ", at) && PEER_ANSWER_TAG.equals(text.substring(start + 1, at));
        return peerLabel || opensTail(text, at) ? endOfBrackets(text, at) : -1;
    }

    /** The index after the uppercase words of a tag name, or -1 when the first word is not one. */
    private static int endOfTagName(String text, int start) {
        int end = endOfWord(text, start);
        if (end - start < 2) {
            return -1;
        }
        while (end + 1 < text.length() && text.charAt(end) == ' ' && isUpper(text.charAt(end + 1))) {
            int next = endOfWord(text, end + 1);
            if (next < text.length() && " ]:".indexOf(text.charAt(next)) < 0) {
                return -1;
            }
            end = next;
        }
        return end;
    }

    /** The index after the word of uppercase letters, digits, {@code -} and {@code _} at {@code start}. */
    private static int endOfWord(String text, int start) {
        if (start >= text.length() || !isUpper(text.charAt(start))) {
            return start;
        }
        int at = start + 1;
        while (at < text.length() && isTagCharacter(text.charAt(at))) {
            at++;
        }
        return at;
    }

    private static boolean isUpper(char c) {
        return c >= 'A' && c <= 'Z';
    }

    private static boolean isTagCharacter(char c) {
        return isUpper(c) || isDigit(c) || "-_".indexOf(c) >= 0;
    }

    private static boolean isDigit(char c) {
        return c >= '0' && c <= '9';
    }

    /** True when what follows the tag name is {@code from <name>}, {@code of <name>} or a {@code key=value} pair. */
    private static boolean opensTail(String text, int at) {
        for (String tail : NAMED_TAILS) {
            if (text.startsWith(tail, at)) {
                return true;
            }
        }
        if (text.charAt(at) != ' ') {
            return false;
        }
        int end = at + 1;
        while (end < text.length() && isKeyCharacter(text.charAt(end))) {
            end++;
        }
        return end > at + 1 && end < text.length() && text.charAt(end) == '=';
    }

    private static boolean isKeyCharacter(char c) {
        return Character.isLetterOrDigit(c) || c == '_';
    }

    /** The index after the bracket that closes the tag, counting nested brackets, within one line; -1 when unclosed. */
    private static int endOfBrackets(String text, int from) {
        int depth = 1;
        for (int i = from; i < text.length() && text.charAt(i) != '\n'; i++) {
            char c = text.charAt(i);
            if (c == '[') {
                depth++;
            } else if (c == ']' && --depth == 0) {
                return i + 1;
            }
        }
        return -1;
    }

    /** The index after the brace that closes the object opening at {@code start}, or the end of the text. */
    private static int endOfJson(String text, int start) {
        int depth = 0;
        int at = start;
        while (at < text.length()) {
            char c = text.charAt(at);
            if (c == '"') {
                at = endOfString(text, at);
                continue;
            }
            if (c == '{') {
                depth++;
            } else if (c == '}' && --depth == 0) {
                return at + 1;
            }
            at++;
        }
        return text.length();
    }

    /** The index after the quote that closes the string opening at {@code start}, or the end of the text. */
    private static int endOfString(String text, int start) {
        int at = start + 1;
        while (at < text.length()) {
            char c = text.charAt(at);
            if (c == '"') {
                return at + 1;
            }
            at += c == '\\' ? 2 : 1;
        }
        return text.length();
    }

    private static int skipWhitespace(String text, int from) {
        int at = from;
        while (at < text.length() && Character.isWhitespace(text.charAt(at))) {
            at++;
        }
        return at;
    }
}
