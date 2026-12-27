package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.chat.TextCut;
import ai.kubemoot.agent.chat.UnreadResult;
import ai.kubemoot.agent.prompt.PromptFiles;
import com.fasterxml.jackson.databind.JsonNode;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.LinkedHashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Optional;
import java.util.Objects;
import java.util.Set;
import java.util.function.Supplier;
import java.util.regex.Pattern;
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
    private static final Pattern PLACEHOLDER = Pattern.compile("\\$\\{[A-Za-z]++}");
    private static final Pattern NOTHING = Pattern.compile("(?!)");
    /** What could break a log line or forge one. */
    private static final Pattern UNPRINTABLE = Pattern.compile("[\\p{Cc}\\p{Zl}\\p{Zp}]");

    private UnreadResults() {}

    /**
     * Matches one whole line of the unread view, as written or copied into a list or a quote; a line
     * with more text after it is not one. When the section has no words of its own (empty, or only
     * placeholders and punctuation), nothing matches.
     */
    static Pattern line() {
        String[] literals = PLACEHOLDER.split(PromptFiles.section(FILE, GROUP_SECTION), -1);
        if (Arrays.stream(literals).noneMatch(part -> part.chars().anyMatch(Character::isLetter))) {
            return NOTHING;
        }
        String words = Arrays.stream(literals).map(Pattern::quote).collect(Collectors.joining("[^\\n]*?"));
        return Pattern.compile("(?m)^[ \\t>*-]*+" + words + "[ \\t*]*+$\\n?");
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
        String key = text(node, UnreadResult.KEY, UnreadResult.MAX_KEY_CHARS);
        String tool = text(node, UnreadResult.TOOL, UnreadResult.MAX_TOOL_CHARS);
        long bytes = node.path(UnreadResult.BYTES).canConvertToLong() ? node.path(UnreadResult.BYTES).asLong() : -1;
        if (tool.isEmpty() || bytes < 0 || !ownKey(key, sender)) {
            return Optional.empty();
        }
        return Optional.of(new UnreadResult(key, tool, bytes, node.path(UnreadResult.ROWS).asInt(-1)));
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
        var listed = new LinkedHashSet<String>();
        messages.forEach(m -> m.unread().forEach(u -> listed.add(u.key())));
        if (listed.isEmpty()) {
            return "";
        }
        var groups = groups(listed, shownWhole, stored.get());
        return groups.isEmpty() ? "" : render(groups);
    }

    private record Group(String agent, String tool) {}

    private record Total(int count, long bytes) {
        Total plus(Total other) {
            return new Total(count + other.count, bytes + other.bytes);
        }
    }

    /** What makes two stored calls count once: the same agent, tool and arguments. */
    private record Reading(String agent, String tool, String args) {
        /** Arguments the store cut may differ beyond the cut, so such a call is only itself. */
        static Reading of(ThreadCatalog.Entry call) {
            String args = call.args().endsWith(TextCut.MARKER) ? call.args() + call.key() : call.args();
            return new Reading(call.agent(), call.tool(), args);
        }
    }

    /** The listed keys that are stored, by producer and tool, with the sizes the store holds. */
    private static Map<Group, Total> groups(Set<String> listed, Set<String> shownWhole,
                                            StoredResults.Source source) {
        var held = new LinkedHashMap<String, ThreadCatalog.Entry>();
        source.calls().forEach(c -> held.put(c.relativeKey(source.prefix()), c));
        var readings = new LinkedHashMap<Reading, ThreadCatalog.Entry>();
        for (String key : listed) {
            var call = held.get(key);
            if (call == null) {
                log.warn("Dropped the unread result '{}': the thread holds no stored result under it", forLog(key));
            } else {
                readings.put(Reading.of(call), call);
            }
        }
        shownWhole.stream().map(held::get).filter(Objects::nonNull).map(Reading::of).forEach(readings::remove);
        var groups = new LinkedHashMap<Group, Total>();
        readings.values().forEach(call -> groups.merge(new Group(call.agent(), call.tool()),
                new Total(1, call.bytes()), Total::plus));
        return groups;
    }

    private static String render(Map<Group, Total> groups) {
        var out = new StringBuilder("\n");
        groups.forEach((group, total) -> out.append(PromptFiles.render(FILE, GROUP_SECTION, Map.of(
                "agent", group.agent(), "tool", group.tool(),
                "count", Integer.toString(total.count()), "bytes", Long.toString(total.bytes())))).append('\n'));
        return out.toString();
    }
}
