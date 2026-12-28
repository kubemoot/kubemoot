package ai.kubemoot.agent.chat;

import ai.kubemoot.agent.mcp.WorkspaceTools;
import ai.kubemoot.agent.prompt.PromptFiles;
import java.util.Arrays;
import java.util.List;
import java.util.Map;
import java.util.concurrent.ConcurrentHashMap;
import java.util.regex.Pattern;
import java.util.stream.Collectors;

/**
 * The text form of the file descriptions an agent's contribution carries, shared by the code that
 * writes them ({@link ToolCallLedger}), the compute contract that looks for stored results in its
 * input, and the coordinator that removes the internal lines from the user-facing answer. One
 * definition, so the writer and the readers cannot drift.
 *
 * <p>A result small enough for the discussion ({@link DiscussionRoom}) follows its call line whole,
 * between {@code [RESULT]} and {@code [END RESULT]} ({@code [FAILED RESULT]} when the tool
 * returned an error). A call that succeeded with an empty result (nothing, or only white space)
 * always has the block {@code [EMPTY RESULT]} instead, so an empty result is never mistaken for a
 * result that is only in its file. The result blocks are data; the other lines only describe files.
 */
public final class CallManifest {

    /** Opens the header line: {@code [WORKSPACE agent=... calls=N errors=E prefix=...]}. */
    public static final String HEADER_PREFIX = "[WORKSPACE ";

    /** Opens a call line: {@code [CALL key=<key> tool=<tool> call=<key>.call args=... bytes=... rows=... error=...]}. */
    public static final String CALL_PREFIX = "[CALL key=";

    /** Opens the line of a call whose result could not be written: {@code [NOT STORED tool=<tool> ...]}. */
    public static final String NOT_STORED_PREFIX = "[NOT STORED tool=";

    /**
     * Opens the line of a call by an agent that does not store its results:
     * {@code [CALL tool=<tool> args=... type=... bytes=... rows=... error=... stored=no]}. It has no
     * key, because nothing was stored to read; a posted result follows it. A result that is not
     * posted gets a {@link #NOT_STORED_PREFIX} line with {@link #notKeptNote()}.
     */
    public static final String UNSTORED_CALL_PREFIX = "[CALL tool=";

    /** The prompt file that holds the words of the lines this class describes. */
    public static final String FILE = "call-manifest.md";

    /** What a {@code [NOT STORED ...]} line says of a call whose agent stores nothing and whose result is not posted. */
    public static String notKeptNote() {
        return PromptFiles.section(FILE, "not-kept");
    }

    /** What a {@code [NOT STORED ...]} line says of a call whose write failed. */
    public static String writeFailedNote() {
        return PromptFiles.section(FILE, "write-failed");
    }

    /**
     * What is appended to a result's key to name the call's working: its arguments exactly as the
     * model sent them (the program, the query, the parameters), stored beside the result.
     */
    public static final String WORKING_SUFFIX = ".call";

    /** The field of a stored call line that names its working's key: {@code call=<agent>/<nnn>-<tool>.call}. */
    public static final String WORKING_FIELD = "call=";

    /** The value of {@link #WORKING_FIELD} when the result is stored and its working could not be written. */
    public static final String WORKING_UNAVAILABLE = "unavailable";

    /** What the closing line says of the workings, so a reader knows the call= key opens the call itself. */
    public static String workingNote() {
        return PromptFiles.render(FILE, "working-note", Map.of("code_tool", WorkspaceTools.CODE_TOOL, "suffix", WORKING_SUFFIX));
    }

    /** The key of the working of the call whose result is stored under {@code resultKey}. */
    public static String workingKeyOf(String resultKey) {
        return resultKey + WORKING_SUFFIX;
    }

    /** Opens the closing line that says where the results are; the prompt file is the one source of the words. */
    public static String footerPrefix() {
        return PromptFiles.section(FILE, "footer-prefix");
    }

    /** A header line with its line break. */
    public static final Pattern HEADER_LINE = Pattern.compile("\\[WORKSPACE [^\\]]*+\\]\\n?");

    /** A call line: group 1 is the object key, group 2 the tool. */
    public static final Pattern CALL_LINE =
            Pattern.compile("\\[CALL key=([^\\]\\s]++) tool=([^\\]\\s]++)[^\\]]*+\\]");

    /** A call line of an agent that stores nothing. */
    public static final Pattern UNSTORED_CALL_LINE = Pattern.compile("\\[CALL tool=[^\\]]*+\\]");

    /**
     * Opens the line of an agent that had tools and called none: {@code [NO CALL agent=<name> tools=<n>: ...]}.
     * It tells the readers of the finding (the fact-checkers, the synthesis) what the finding does not
     * rest on; it is a statement about the answer's grounding, not an error and not a retry.
     */
    public static final String NO_CALL_PREFIX = "[NO CALL agent=";

    /** A no-call line. */
    public static final Pattern NO_CALL_LINE = Pattern.compile("\\n?\\[NO CALL agent=[^\\]]*+\\]");

    /** The no-call line of {@code agent}, which was offered {@code toolCount} tools and called none. */
    public static String noCallLine(String agent, int toolCount) {
        return NO_CALL_PREFIX + agent + " tools=" + toolCount + ": " + PromptFiles.section(FILE, "no-call") + "]";
    }

    /** A not-stored line. */
    public static final Pattern NOT_STORED_LINE = Pattern.compile("\\[NOT STORED tool=[^\\]]*+\\]");

    /** The line that counts the calls a long manifest leaves out. */
    public static Pattern omittedLinePattern() {
        return countLinePattern("omitted");
    }

    /** The bracketed line whose words are the section, with the count in place of {@code ${count}}. */
    private static Pattern countLinePattern(String section) {
        String words = PromptFiles.sectionHolding(FILE, section, COUNT);
        int at = words.indexOf(COUNT);
        return compiled("\\n?\\[" + Pattern.quote(words.substring(0, at)) + "\\d++"
                + Pattern.quote(words.substring(at + COUNT.length())) + "\\]");
    }

    /** Patterns built from the prompt files, compiled once per distinct text: the callers run on every call line. */
    private static final Map<String, Pattern> COMPILED = new ConcurrentHashMap<>();

    private static Pattern compiled(String regex) {
        return COMPILED.computeIfAbsent(regex, Pattern::compile);
    }

    private static final String COUNT = "${count}";

    /** The closing line that says where the results and the workings of the calls under {@code prefix} are. */
    public static String footer(String prefix) {
        String keyHint = prefix.isEmpty()
                ? PromptFiles.section(FILE, "key-hint-none")
                : PromptFiles.render(FILE, "key-hint", Map.of("prefix", prefix));
        return PromptFiles.renderHolding(FILE, "footer", "${footer_prefix}", Map.ofEntries(
                Map.entry("footer_prefix", footerPrefix()),
                Map.entry("working_note", workingNote()),
                Map.entry("query", WorkspaceTools.QUERY), Map.entry("describe", WorkspaceTools.DESCRIBE),
                Map.entry("head", WorkspaceTools.HEAD), Map.entry("tail", WorkspaceTools.TAIL),
                Map.entry("grep", WorkspaceTools.GREP), Map.entry("code", WorkspaceTools.CODE_TOOL),
                Map.entry("mount", WorkspaceTools.MOUNT), Map.entry("key_hint", keyHint)));
    }

    /** Stands for the prefix while the closing line's pattern is made. */
    private static final String ANY_PREFIX = "\u0002";

    /** The closing line of an agent's contribution, up to its end, whatever words follow the opening ones. */
    public static Pattern footerLine() {
        return compiled("\\n?" + Pattern.quote(footerPrefix()) + "[^\\n]*+");
    }

    /**
     * The closing line as {@link #footer} writes it, whole, with any prefix or none, and the line
     * break before it. A line that only begins with the same words is not it.
     */
    public static Pattern wholeFooterLine() {
        String prefixed = Arrays.stream(footer(ANY_PREFIX).split(ANY_PREFIX, -1))
                .map(Pattern::quote).collect(Collectors.joining("[^\\s*]*+"));
        return compiled("(?m)\\n?^(?:" + prefixed + "|" + Pattern.quote(footer("")) + ")$");
    }

    /** Opens the block that holds a call's whole result. */
    public static final String RESULT_OPEN = "[RESULT]";

    /** Opens the block that holds the error text of a failed call. */
    public static final String FAILED_RESULT_OPEN = "[FAILED RESULT]";

    /** Opens the block that says a successful call returned nothing. */
    public static final String EMPTY_RESULT_OPEN = "[EMPTY RESULT]";

    /** The whole block of a successful call whose result is empty. */
    public static String emptyResultText() {
        return EMPTY_RESULT_OPEN + "\n" + PromptFiles.section(FILE, "empty-result") + "\n" + RESULT_CLOSE;
    }

    /** The block of a failed call that returned no text. */
    public static String failedNoTextText() {
        return FAILED_RESULT_OPEN + "\n" + PromptFiles.section(FILE, "failed-no-text") + "\n" + RESULT_CLOSE;
    }

    /** The blocks the ledger writes itself: they hold no data, and a call that has one is dropped before a call with data. */
    public static List<String> noDataBlocks() {
        return List.of(emptyResultText(), failedNoTextText());
    }

    /** Closes each block. */
    public static final String RESULT_CLOSE = "[END RESULT]";

    /** A block of a result; group 1 is the result as the tool returned it. */
    public static final Pattern RESULT_BLOCK = Pattern.compile(
            Pattern.quote(RESULT_OPEN) + "\\n(.*?)\\n" + Pattern.quote(RESULT_CLOSE) + "\\n?", Pattern.DOTALL);

    /** A block of the error text of a failed call; group 1 is the text. */
    public static final Pattern FAILED_RESULT_BLOCK = Pattern.compile(
            Pattern.quote(FAILED_RESULT_OPEN) + "\\n(.*?)\\n" + Pattern.quote(RESULT_CLOSE) + "\\n?",
            Pattern.DOTALL);

    /** The text that marks the start of any call line, stored or not. */
    public static final List<String> CALL_PREFIXES = List.of(CALL_PREFIX, UNSTORED_CALL_PREFIX);

    /** The markers that open a result block: a result, an error text, an empty result. */
    public static final List<String> RESULT_OPENERS = List.of(RESULT_OPEN, FAILED_RESULT_OPEN, EMPTY_RESULT_OPEN);

    /** The line that counts the calls an agent that stores nothing leaves out: their results are not available. */
    public static Pattern omittedUnstoredLinePattern() {
        return countLinePattern("omitted-unstored");
    }

    /** The block of an empty result, with its line break. */
    public static Pattern emptyResultBlock() {
        return compiled(Pattern.quote(emptyResultText()) + "\\n?");
    }

    /** Most characters of the descriptions an agent's contribution carries. */
    public static final int MAX_CHARS = 4_000;

    /**
     * Most characters of results one contribution carries. With the descriptions
     * ({@link #MAX_CHARS}) the total stays within the most an agent's statement may hold on the bus.
     */
    public static final int MAX_INLINE_CHARS = 20_000;

    /** Most characters of a call's arguments in a manifest or catalog line. */
    public static final int ARGS_SUMMARY_CHARS = 60;

    /** A run of the white space Go's strings.Fields-style folding in workspace-access treats as space: ASCII only. */
    private static final Pattern ASCII_SPACE_RUNS = Pattern.compile("[ \\t\\n\\x0B\\f\\r]+");

    private CallManifest() {}

    /** The patterns of the result blocks: a result, an error text, an empty result. */
    public static List<Pattern> resultBlocks() {
        return List.of(RESULT_BLOCK, FAILED_RESULT_BLOCK, emptyResultBlock());
    }

    /** The text without any result block: a result, an error text or an empty result. */
    public static String withoutResultBlocks(String text) {
        String out = text;
        for (Pattern block : resultBlocks()) {
            out = block.matcher(out).replaceAll("");
        }
        return out;
    }

    /**
     * The markers a posted or read result must not hold: each would close a block or pose as one of
     * the discussion's own lines. The writer ({@link ToolCallLedger}) and the reader
     * (StoredResults) both refuse a result that holds one.
     */
    public static final List<String> RESULT_MARKERS = java.util.stream.Stream.concat(
            java.util.stream.Stream.of(CALL_PREFIX, UNSTORED_CALL_PREFIX, NOT_STORED_PREFIX, HEADER_PREFIX, RESULT_CLOSE),
            RESULT_OPENERS.stream()).toList();

    /** Opens every line of a reading task. */
    public static final String READING_PREFIX = "[READING]";

    /** The prompt file and sections of the lines that say which stored results nobody read, or reported nothing from. */
    private static final String UNREAD_FILE = "context-blocks.md";
    private static final List<String> UNREAD_SECTIONS = List.of("unread-group", "unreported-group");

    /**
     * The text with every marker of the runtime's own lines made harmless: the {@link #RESULT_MARKERS} and the
     * lines {@link #defuseReplyLines} handles.
     */
    public static String defuseMarkers(String text) {
        String out = defuseReplyLines(text);
        for (String marker : RESULT_MARKERS) {
            out = out.replace(marker, "(" + marker.substring(1));
        }
        return out;
    }

    /**
     * The text with a reading-task line and an unread-results line made harmless. A reply an agent posts is
     * cleared of these alone, since it may rightly quote a line of a stored call.
     */
    static String defuseReplyLines(String text) {
        String out = text.replace(READING_PREFIX, "(" + READING_PREFIX.substring(1));
        for (String section : UNREAD_SECTIONS) {
            String opening = opening(PromptFiles.section(UNREAD_FILE, section));
            if (!opening.isBlank()) {
                out = out.replace(opening, "(" + opening);
            }
        }
        return out;
    }

    /** The words of a line's format before its first placeholder. */
    private static String opening(String format) {
        int at = format.indexOf("${");
        return at < 0 ? format : format.substring(0, at);
    }

    /** True when {@code text} holds a marker of the discussion's own format. */
    public static boolean holdsMarker(String text) {
        return RESULT_MARKERS.stream().anyMatch(text::contains);
    }

    /** The line, with its leading line break, that says {@code count} calls of an agent that stores nothing are not listed. */
    public static String omittedUnstoredLine(int count) {
        return "\n[" + PromptFiles.render(FILE, "omitted-unstored", Map.of("count", String.valueOf(count))) + "]";
    }

    /** The line, with its leading line break, that says {@code count} calls are not listed. */
    public static String omittedLine(int count) {
        return "\n[" + PromptFiles.render(FILE, "omitted", Map.of("count", String.valueOf(count))) + "]";
    }

    /**
     * The arguments on one line, cut at {@link #ARGS_SUMMARY_CHARS} characters. Arguments that
     * were shortened end with "... (args cut at N of M chars)", M being the length of the one-line
     * form, so a cut cannot be read as the real call. Square brackets become parentheses so a list
     * in the arguments cannot end the [CALL ...] line early. workspace-access's {@code argsSummary}
     * gives the same text.
     */
    public static String argsSummary(String arguments) {
        String one = oneLineArgs(arguments);
        int chars = one.codePointCount(0, one.length());
        if (chars <= ARGS_SUMMARY_CHARS) {
            return one;
        }
        return one.substring(0, one.offsetByCodePoints(0, ARGS_SUMMARY_CHARS)) + "... (args cut at "
                + ARGS_SUMMARY_CHARS + " of " + chars + " chars)";
    }

    /** The {@code args=...} part of a call line, in the manifest and in the catalog. */
    public static String argsField(String arguments) {
        return "args=" + argsSummary(arguments);
    }

    /** The text without one leading and one trailing ASCII space (runs are already folded to one). */
    static String withoutEdgeSpace(String text) {
        int start = text.startsWith(" ") ? 1 : 0;
        int end = text.length() > start && text.endsWith(" ") ? text.length() - 1 : text.length();
        return text.substring(start, end);
    }

    private static String oneLineArgs(String arguments) {
        String one = arguments == null ? ""
                : withoutEdgeSpace(ASCII_SPACE_RUNS.matcher(neutralize(arguments)).replaceAll(" "))
                        .replace('[', '(').replace(']', ')');
        return one.isEmpty() ? "{}" : one;
    }

    private static final Pattern CONTROL_CHARS = Pattern.compile("[\\p{Cc}\\u2028\\u2029]");

    /** The text with every control character (an escape, a line separator) turned into a space, so it cannot act on a terminal or end a line. */
    public static String neutralize(String text) {
        return CONTROL_CHARS.matcher(text).replaceAll(" ");
    }
}
