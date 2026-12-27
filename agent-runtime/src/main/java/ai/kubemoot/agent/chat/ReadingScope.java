package ai.kubemoot.agent.chat;

import ai.kubemoot.agent.mcp.WorkspaceTools;
import com.fasterxml.jackson.core.JsonProcessingException;
import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import java.util.LinkedHashSet;
import java.util.Set;

/**
 * Marks the thread that runs a reading turn and keeps the keys its successful workspace read calls
 * named. While it is bound, the tool loop answers an oversized result with the error that asks for
 * less, never with a stand-in, so a reading leaves nothing unread behind it. Bound with
 * try-with-resources.
 */
public final class ReadingScope implements AutoCloseable {

    private static final int MAX_KEYS = 64;
    private static final ObjectMapper MAPPER = new ObjectMapper();
    private static final ThreadLocal<ReadingScope> CURRENT = new ThreadLocal<>();

    private final ReadingScope previous;
    private final Set<String> keys = new LinkedHashSet<>();

    private ReadingScope(ReadingScope previous) {
        this.previous = previous;
    }

    /** Binds a reading turn to this thread. */
    public static ReadingScope bind() {
        var scope = new ReadingScope(CURRENT.get());
        CURRENT.set(scope);
        return scope;
    }

    /** True while a reading turn runs on this thread. */
    public static boolean active() {
        return CURRENT.get() != null;
    }

    /** The keys, or key patterns, the turn has read. */
    public Set<String> keys() {
        return Set.copyOf(keys);
    }

    /**
     * Notes a tool call of the turn. It counts when it read stored data and {@code failed} is false: the
     * keys are its {@code key} argument, or the values of its {@code artifacts} tables. Without a bound
     * turn it does nothing.
     */
    static void note(String toolName, String arguments, boolean failed) {
        ReadingScope scope = CURRENT.get();
        if (scope == null || failed || !WorkspaceTools.readsData(toolName)) {
            return;
        }
        try {
            JsonNode args = MAPPER.readTree(arguments == null ? "{}" : arguments);
            scope.add(args.path("key"));
            args.path("artifacts").forEach(scope::add);
        } catch (JsonProcessingException e) {
            // arguments that are not JSON name no key, and the tool had nothing to read either
        }
    }

    private void add(JsonNode key) {
        if (key.isTextual() && key.asText().length() <= UnreadResult.MAX_KEY_CHARS && keys.size() < MAX_KEYS) {
            keys.add(key.asText());
        }
    }

    @Override
    public void close() {
        if (previous == null) {
            CURRENT.remove();
        } else {
            CURRENT.set(previous);
        }
    }
}
