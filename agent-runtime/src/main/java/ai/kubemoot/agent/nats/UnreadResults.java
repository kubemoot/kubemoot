package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.chat.TextCut;
import ai.kubemoot.agent.chat.UnreadResult;
import ai.kubemoot.agent.prompt.PromptFiles;
import com.fasterxml.jackson.databind.JsonNode;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collection;
import java.util.LinkedHashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Optional;
import java.util.Objects;
import java.util.Set;
import java.util.function.Supplier;
import java.util.regex.Pattern;
import java.util.stream.Stream;
import java.util.stream.Collectors;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

/**
 * The stored results of a thread that nobody has read, as the coordinator sees them: what a
 * signal lists ({@link #received}), checked against the thread's stored calls and grouped by
 * producer and tool ({@link #view}). The words are sections of context-blocks.md, and the pattern
 * that finds a line of them again ({@link #line}) is made from the same words.
 */
final class UnreadResults {

    private static final Logger log = LoggerFactory.getLogger(UnreadResults.class);
    private static final String FILE = "context-blocks.md";
    private static final String FIELD_METADATA = "metadata";
    private static final String GROUP_SECTION = "unread-group";
    private static final String SILENT_SECTION = "unreported-group";
    private static final Pattern PLACEHOLDER = Pattern.compile("\\$\\{[A-Za-z]++}");
    /** Matches no text at all: no position is both a word boundary and not one. */
    static final Pattern NOTHING = Pattern.compile("\\b\\B");
    /** What could break a log line or forge one. */
    private static final Pattern UNPRINTABLE = Pattern.compile("[\\p{Cc}\\p{Zl}\\p{Zp}]");

    private UnreadResults() {}

    /**
     * Matches one whole line of the unread view, read by nobody or read with nothing reported, as written
     * or copied into a list or a quote; a line with more text after it is not one. A section with no words
     * of its own (empty, or only placeholders and punctuation) matches nothing.
     */
    static Pattern line() {
        String lines = Stream.of(GROUP_SECTION, SILENT_SECTION)
                .map(UnreadResults::words)
                .flatMap(Optional::stream)
                .collect(Collectors.joining("|"));
        return lines.isEmpty() ? NOTHING : Pattern.compile("(?m)^[ \\t>*-]*+(?:" + lines + ")[ \\t*]*+$\\n?");
    }

    /** The pattern of a section's words, with any text where a placeholder stands. */
    private static Optional<String> words(String section) {
        String[] literals = PLACEHOLDER.split(PromptFiles.section(FILE, section), -1);
        if (Arrays.stream(literals).noneMatch(part -> part.chars().anyMatch(Character::isLetter))) {
            return Optional.empty();
        }
        return Optional.of(Arrays.stream(literals).map(Pattern::quote).collect(Collectors.joining("[^\\n]*?")));
    }

    /** {@code value} from a message, fit for a log line: bounded, and without control characters. */
    static String forLog(String value) {
        if (value == null) {
            return "";
        }
        String bounded = TextCut.truncate(value, UnreadResult.MAX_KEY_CHARS);
        return UNPRINTABLE.matcher(bounded).replaceAll("?");
    }

    /**
     * The unread results {@code message} lists for its sender; empty when it lists none. An entry that
     * is malformed, over a bound or not under the sender's own keys is dropped and logged.
     */
    static List<UnreadResult> received(JsonNode message, String sender) {
        JsonNode listed = message.path(FIELD_METADATA).path(UnreadResult.METADATA_KEY);
        if (listed.isMissingNode() || listed.isNull()) {
            return List.of();
        }
        if (!listed.isArray() || sender == null || sender.isEmpty()) {
            log.warn("Dropped the unread results of a signal from '{}': not a list, or no sender", forLog(sender));
            return List.of();
        }
        var accepted = new ArrayList<UnreadResult>();
        for (int i = 0; i < Math.min(listed.size(), UnreadResult.MAX_ENTRIES); i++) {
            entry(listed.get(i), sender).ifPresent(accepted::add);
        }
        if (accepted.size() < listed.size()) {
            log.warn("Dropped {} of {} unread results listed by '{}': malformed, over a bound or not its own",
                    listed.size() - accepted.size(), listed.size(), forLog(sender));
        }
        return List.copyOf(accepted);
    }

    private static Optional<UnreadResult> entry(JsonNode node, String sender) {
        String key = text(node, UnreadResult.KEY_FIELD, UnreadResult.MAX_KEY_CHARS);
        String tool = text(node, UnreadResult.TOOL_FIELD, UnreadResult.MAX_TOOL_CHARS);
        long bytes = node.path(UnreadResult.BYTES_FIELD).canConvertToLong() ? node.path(UnreadResult.BYTES_FIELD).asLong() : -1;
        if (tool.isEmpty() || bytes < 0 || !ownKey(key, sender)) {
            return Optional.empty();
        }
        return Optional.of(new UnreadResult(key, tool, bytes, node.path(UnreadResult.ROWS_FIELD).asInt(-1)));
    }

    /** The field's text, or empty when it is absent, not text or longer than {@code max}. */
    private static String text(JsonNode node, String field, int max) {
        JsonNode value = node.path(field);
        return value.isTextual() && value.asText().length() <= max ? value.asText() : "";
    }

    /** True when {@code key} is {@code <sender>/<name>}, relative to the thread. */
    private static boolean ownKey(String key, String sender) {
        String own = sender + "/";
        return key.startsWith(own) && key.length() > own.length() && key.indexOf('/', own.length()) < 0;
    }

    /**
     * The lines for the coordinator's view, or empty when nothing is unread. A listed key counts only
     * when {@code stored}, read only when something is listed, holds a successful call under it. A
     * contribution a recheck replaced still counts: its results stay stored and unread. Calls of one
     * agent with the same tool and arguments, a recheck's copy or a fresh call, are one result of the
     * size of the last one listed, and are left out when {@code shownWhole} holds any of them.
     */
    static String view(List<DiscussionOrchestrator.MessageRecord> messages, Supplier<StoredResults.Source> stored,
                       Set<String> shownWhole) {
        return view(messages, stored, shownWhole, Set.of());
    }

    /** As {@link #view(List, Supplier, Set)}, without the results a reader read ({@code readKeys}). */
    static String view(List<DiscussionOrchestrator.MessageRecord> messages, Supplier<StoredResults.Source> stored,
                       Set<String> shownWhole, Set<String> readKeys) {
        return view(messages, stored, shownWhole, readKeys, Set.of());
    }

    /**
     * As {@link #view(List, Supplier, Set, Set)}, with the results a reader read and reported nothing from
     * ({@code silentKeys}) listed as such instead of as not read.
     */
    static String view(List<DiscussionOrchestrator.MessageRecord> messages, Supplier<StoredResults.Source> stored,
                       Set<String> shownWhole, Set<String> readKeys, Set<String> silentKeys) {
        var opened = new LinkedHashSet<>(readKeys);
        opened.addAll(silentKeys);
        var notRead = unread(messages, stored, shownWhole, opened);
        var unreported = silentKeys.isEmpty() ? List.<Unread>of()
                : without(unread(messages, stored, shownWhole, readKeys), notRead);
        if (notRead.isEmpty() && unreported.isEmpty()) {
            return "";
        }
        return "\n" + render(GROUP_SECTION, notRead) + render(SILENT_SECTION, unreported);
    }

    /** What each group of {@code all} holds beyond the same group of {@code part}; an empty rest is left out. */
    private static List<Unread> without(List<Unread> all, List<Unread> part) {
        var held = part.stream().collect(Collectors.toMap(u -> new Group(u.agent(), u.tool()), u -> u));
        return all.stream()
                .map(u -> rest(u, held.get(new Group(u.agent(), u.tool()))))
                .filter(u -> u.count() > 0)
                .toList();
    }

    private static Unread rest(Unread all, Unread part) {
        return part == null ? all : new Unread(all.agent(), all.tool(), all.count() - part.count(),
                all.bytes() - part.bytes(), all.keys(), all.pattern());
    }

    /** One group of unread results: its producer and tool, their size and keys, and the pattern that reads them all. */
    record Unread(String agent, String tool, int count, long bytes, List<String> keys, String pattern) {
    }

    /**
     * What nobody has read, by group, as {@link #view(List, Supplier, Set, Set)} describes it. A result is
     * read when a key in {@code readKeys}, a key or a pattern with {@code *}, names it; a group counts only
     * what remains, and is gone when nothing does.
     */
    static List<Unread> unread(List<DiscussionOrchestrator.MessageRecord> messages,
                               Supplier<StoredResults.Source> stored, Set<String> shownWhole, Set<String> readKeys) {
        var listed = new LinkedHashSet<String>();
        messages.forEach(m -> m.unread().forEach(u -> listed.add(u.key())));
        if (listed.isEmpty()) {
            return List.of();
        }
        return groups(listed, shownWhole, readKeys, stored.get());
    }

    /** True when {@code read} is {@code key}, or a pattern that {@code *} stands for part of it in. */
    static boolean names(String read, String key) {
        String[] parts = read.split(Pattern.quote("*"), -1);
        if (parts.length == 1) {
            return read.equals(key);
        }
        String last = parts[parts.length - 1];
        if (!key.startsWith(parts[0]) || !key.endsWith(last)) {
            return false;
        }
        int at = parts[0].length();
        for (int i = 1; i < parts.length - 1; i++) {
            at = key.indexOf(parts[i], at);
            if (at < 0) {
                return false;
            }
            at += parts[i].length();
        }
        return at <= key.length() - last.length();
    }

    private record Group(String agent, String tool) {}

    /** What makes two stored calls count once: the same agent, tool and arguments. */
    private record Reading(String agent, String tool, String args) {
        /** Arguments the store cut may differ beyond the cut, so such a call is only itself. */
        static Reading of(ThreadCatalog.Entry call) {
            String args = call.args().endsWith(TextCut.MARKER) ? call.args() + call.key() : call.args();
            return new Reading(call.agent(), call.tool(), args);
        }
    }

    /** The listed keys that are stored and unread, by producer and tool, with the sizes the store holds. */
    private static List<Unread> groups(Set<String> listed, Set<String> shownWhole, Set<String> readKeys,
                                       StoredResults.Source source) {
        var held = new LinkedHashMap<String, ThreadCatalog.Entry>();
        source.calls().forEach(c -> held.put(c.relativeKey(source.prefix()), c));
        var readings = new LinkedHashMap<Reading, ThreadCatalog.Entry>();
        var keys = new LinkedHashMap<Group, List<String>>();
        for (String key : listed) {
            var call = held.get(key);
            if (call == null) {
                log.warn("Dropped the unread result '{}': the thread holds no stored result under it", forLog(key));
            } else {
                readings.put(Reading.of(call), call);
                keys.computeIfAbsent(new Group(call.agent(), call.tool()), g -> new ArrayList<>()).add(key);
            }
        }
        Stream.concat(shownWhole.stream().map(held::get).filter(Objects::nonNull),
                        held.values().stream().filter(c -> isRead(c, readKeys, source.prefix())))
                .map(Reading::of)
                .forEach(readings::remove);
        keys.values().forEach(own -> own.removeIf(k -> !readings.containsKey(Reading.of(held.get(k)))));
        return keys.entrySet().stream()
                .map(group -> unreadOf(group.getKey(), group.getValue(), readings.values(), source.prefix()))
                .filter(u -> u.count() > 0)
                .toList();
    }

    private static boolean isRead(ThreadCatalog.Entry call, Set<String> readKeys, String prefix) {
        String key = call.relativeKey(prefix);
        return readKeys.stream().anyMatch(read -> names(read, key) || names(read, prefix + key));
    }

    private static Unread unreadOf(Group group, List<String> keys, Collection<ThreadCatalog.Entry> readings,
                                   String prefix) {
        var own = readings.stream()
                .filter(c -> c.agent().equals(group.agent()) && c.tool().equals(group.tool()))
                .toList();
        String pattern = own.isEmpty() ? "" : own.get(0).pattern(prefix);
        return new Unread(group.agent(), group.tool(), own.size(),
                own.stream().mapToLong(ThreadCatalog.Entry::bytes).sum(), List.copyOf(keys), pattern);
    }

    private static String render(String section, List<Unread> groups) {
        var out = new StringBuilder();
        groups.forEach(group -> out.append(PromptFiles.render(FILE, section, Map.of(
                "agent", group.agent(), "tool", group.tool(),
                "count", Integer.toString(group.count()), "bytes", Long.toString(group.bytes())))).append('\n'));
        return out.toString();
    }

    /** The stored calls under one key or pattern: how many, the first of them, their rows and bytes in all. */
    record Held(int count, boolean single, ThreadCatalog.Entry first, String rowsShown, long bytes) {}

    /** What the thread holds under {@code key}, errors left out; empty when nothing is recorded there. */
    static Optional<Held> held(String key, StoredResults.Source source) {
        var calls = source.calls().stream()
                .filter(c -> !c.error() && names(key, c.relativeKey(source.prefix())))
                .toList();
        if (calls.isEmpty()) {
            return Optional.empty();
        }
        String rows = calls.stream().allMatch(c -> c.rows() >= 0)
                ? Long.toString(calls.stream().mapToLong(ThreadCatalog.Entry::rows).sum()) : "?";
        return Optional.of(new Held(calls.size(), calls.size() == 1, calls.get(0), rows,
                calls.stream().mapToLong(ThreadCatalog.Entry::bytes).sum()));
    }
}
