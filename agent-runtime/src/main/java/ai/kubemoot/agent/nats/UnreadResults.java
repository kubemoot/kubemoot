package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.chat.UnreadResult;
import ai.kubemoot.agent.prompt.PromptFiles;
import com.fasterxml.jackson.databind.JsonNode;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Optional;
import java.util.Set;
import java.util.function.Supplier;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

/**
 * The stored results of a thread that nobody has read, as the coordinator sees them: what a
 * signal lists ({@link #received}), checked against the thread's stored calls and grouped by
 * producer and tool ({@link #view}). The words are sections of context-blocks.md.
 */
final class UnreadResults {

    private static final Logger log = LoggerFactory.getLogger(UnreadResults.class);
    private static final String FILE = "context-blocks.md";
    private static final String FIELD_METADATA = "metadata";

    private UnreadResults() {}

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
            log.warn("Dropped the unread results of a signal from '{}': not a list, or no sender", sender);
            return List.of();
        }
        var accepted = new ArrayList<UnreadResult>();
        for (int i = 0; i < Math.min(listed.size(), UnreadResult.MAX_ENTRIES); i++) {
            entry(listed.get(i), sender).ifPresent(accepted::add);
        }
        if (accepted.size() < listed.size()) {
            log.warn("Dropped {} of {} unread results listed by '{}': malformed, over a bound or not its own",
                    listed.size() - accepted.size(), listed.size(), sender);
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
     * when {@code stored}, read only when something is listed, holds a successful call under it, and
     * not when {@code shownWhole} holds it. A replaced contribution lists nothing: its successor does.
     */
    static String view(List<DiscussionOrchestrator.MessageRecord> messages, Supplier<StoredResults.Source> stored,
                       Set<String> shownWhole) {
        var listed = new LinkedHashMap<String, String>();
        messages.stream().filter(m -> !m.replaced())
                .forEach(m -> m.unread().forEach(u -> listed.put(u.key(), m.agentName())));
        if (listed.isEmpty()) {
            return "";
        }
        listed.keySet().removeAll(shownWhole);
        var groups = groups(listed, stored.get());
        return groups.isEmpty() ? "" : render(groups);
    }

    private record Group(String agent, String tool) {}

    private record Total(int count, long bytes) {
        Total plus(Total other) {
            return new Total(count + other.count, bytes + other.bytes);
        }
    }

    /** The listed keys that are stored, by producer and tool, with the sizes the store holds. */
    private static Map<Group, Total> groups(Map<String, String> listed, StoredResults.Source source) {
        var held = new LinkedHashMap<String, ThreadCatalog.Entry>();
        source.calls().forEach(c -> held.put(c.relativeKey(source.prefix()), c));
        var groups = new LinkedHashMap<Group, Total>();
        listed.forEach((key, agent) -> {
            var call = held.get(key);
            if (call == null) {
                log.warn("Dropped the unread result '{}' listed by '{}': the thread holds no stored result under it",
                        key, agent);
                return;
            }
            groups.merge(new Group(agent, call.tool()), new Total(1, call.bytes()), Total::plus);
        });
        return groups;
    }

    private static String render(Map<Group, Total> groups) {
        var out = new StringBuilder("\n");
        groups.forEach((group, total) -> out.append(PromptFiles.render(FILE, "unread-group", Map.of(
                "agent", group.agent(), "tool", group.tool(),
                "count", Integer.toString(total.count()), "bytes", Long.toString(total.bytes())))).append('\n'));
        return out.toString();
    }
}
