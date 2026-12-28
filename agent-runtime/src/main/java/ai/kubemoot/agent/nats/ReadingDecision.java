package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.chat.CallManifest;
import ai.kubemoot.agent.chat.TextCut;
import ai.kubemoot.agent.chat.UnreadResult;
import ai.kubemoot.agent.prompt.PromptFiles;
import com.fasterxml.jackson.databind.JsonNode;
import java.util.ArrayList;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.regex.Pattern;
import java.util.stream.Collectors;
import java.util.stream.StreamSupport;

/**
 * The words and the answer of the coordinator's one reading decision: the question it is asked, the
 * tasks its JSON reply holds, and the text each reader is given. The words are the sections of
 * reading.md; this class holds no rule about which results matter. A task is kept only when it names
 * an eligible reader and keys of results that are unread.
 */
final class ReadingDecision {

    static final String FILE = "reading.md";
    /** Opens every line of a reading task, so a copy of one is removed from an answer. */
    static final String MARKER = CallManifest.READING_PREFIX;
    /** A whole line of a reading task, as written or copied into a list or a quote. */
    static final Pattern MARKER_LINE = Pattern.compile("(?m)^[ \\t>*-]*+" + Pattern.quote(MARKER) + "[^\\n]*+$\\n?");

    static final int MAX_TASKS = 8;
    static final int MAX_KEYS_PER_TASK = 32;
    static final int MAX_FIND_CHARS = 1000;
    /** The keys of a group listed by name; its pattern covers the rest. */
    static final int KEYS_SHOWN = 20;

    private static final Pattern SPACES = Pattern.compile("\\s++");
    private static final String KEY_QUERY = "query";
    private static final String KEY_KEYS = "keys";
    private static final String KEY_KEY = "key";
    private static final String KEY_TOOL = "tool";

    private ReadingDecision() {
    }

    /**
     * The decision's question: the unread groups with what is stored under each listed key, the agents
     * that can read them, and {@code toolCalls}, the calls one reading turn has.
     */
    static String prompt(String query, List<UnreadResults.Unread> groups, String readers,
                         StoredResults.Source source, int toolCalls) {
        String lines = groups.stream().map(g -> line(g) + results(g, source)).collect(Collectors.joining("\n"));
        return PromptFiles.render(FILE, "decide", Map.of(KEY_QUERY, query == null ? "" : query, "groups", lines,
                "readers", readers, "shape", PromptFiles.section(FILE, "shape"),
                "calls", Integer.toString(toolCalls), "tasks", Integer.toString(MAX_TASKS),
                "atOnce", Integer.toString(ReadingOrder.AT_ONCE)));
    }

    /** One line for each listed key of the group the store knows: its rows and bytes. */
    private static String results(UnreadResults.Unread group, StoredResults.Source source) {
        return group.keys().stream().limit(KEYS_SHOWN)
                .flatMap(key -> UnreadResults.held(key, source).stream().map(held -> "\n" + PromptFiles.render(FILE,
                        "group-result", Map.of(KEY_KEY, key, "rows", held.rowsShown(),
                                "bytes", Long.toString(held.bytes())))))
                .collect(Collectors.joining());
    }

    private static String line(UnreadResults.Unread group) {
        return PromptFiles.render(FILE, "group", Map.of("agent", group.agent(), KEY_TOOL, group.tool(),
                "count", Integer.toString(group.count()), "bytes", Long.toString(group.bytes()),
                "pattern", group.pattern(),
                KEY_KEYS, group.keys().stream().limit(KEYS_SHOWN).collect(Collectors.joining(", "))));
    }

    /** The text {@code task}'s reader is given, each line opened by {@link #MARKER}. */
    static String taskText(String query, ReadingTask task, StoredResults.Source source) {
        String stored = task.keys().stream().map(k -> storedLine(k, source)).collect(Collectors.joining("; "));
        return PromptFiles.render(FILE, "task", Map.of(KEY_QUERY, oneLine(query), "find", oneLine(task.find()),
                KEY_KEYS, String.join(", ", task.keys()), "stored", stored));
    }

    /** What the store holds under {@code key}, a key or a group's pattern, so the reader need not look. */
    private static String storedLine(String key, StoredResults.Source source) {
        return UnreadResults.held(key, source).map(held -> PromptFiles.render(FILE,
                held.single() ? "stored-call" : "stored-group", Map.of(
                        KEY_KEY, key, KEY_TOOL, CallManifest.neutralize(held.first().tool()),
                        "args", CallManifest.argsSummary(held.first().args()),
                        "count", Integer.toString(held.count()), "rows", held.rowsShown(),
                        "bytes", Long.toString(held.bytes()))))
                .orElseGet(() -> PromptFiles.render(FILE, "stored-unknown", Map.of(KEY_KEY, key)));
    }

    private static String oneLine(String text) {
        return text == null ? "" : SPACES.matcher(text).replaceAll(" ").strip();
    }

    /**
     * The tasks of the decision's {@code answer} to question {@code question} of the thread, bounded, numbered
     * from 1; empty when it asks for none. The ids of a later question differ from those of an earlier one, so
     * a late reply never ends a newer task.
     */
    static List<ReadingTask> tasks(JsonNode answer, Set<String> readers, List<UnreadResults.Unread> groups,
                                   int question) {
        String prefix = question == 0 ? "reading-" : "reading-q" + question + "-";
        var allowed = new LinkedHashSet<String>();
        groups.forEach(g -> {
            allowed.add(g.pattern());
            allowed.addAll(g.keys());
        });
        var tasks = new ArrayList<ReadingTask>();
        var seen = new LinkedHashSet<String>();
        for (JsonNode entry : answer.path("readings")) {
            if (tasks.size() == MAX_TASKS) {
                break;
            }
            String reader = entry.path("reader").asText("");
            List<String> keys = keys(entry.path(KEY_KEYS), allowed);
            if (readers.contains(reader) && !keys.isEmpty() && ReadingOrder.hasRoom(tasks, reader)
                    && seen.add(reader + " " + keys)) {
                tasks.add(new ReadingTask(prefix + (tasks.size() + 1), reader, keys,
                        TextCut.truncate(entry.path("find").asText(""), MAX_FIND_CHARS)));
            }
        }
        return tasks;
    }

    private static List<String> keys(JsonNode listed, Set<String> allowed) {
        return StreamSupport.stream(listed.spliterator(), false)
                .map(n -> n.asText(""))
                .filter(k -> k.length() <= UnreadResult.MAX_KEY_CHARS && allowed.contains(k))
                .distinct()
                .limit(MAX_KEYS_PER_TASK)
                .toList();
    }
}
