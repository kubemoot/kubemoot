package ai.kubemoot.agent.chat;

import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;

/**
 * A stored tool result that the discussion does not hold: a tooler's result that was not posted whole,
 * whether the tooler's own model saw it whole or a stand-in. An agent's signal lists
 * them in its metadata under {@link #METADATA_KEY}; this record is the one definition of the
 * field, its names and its bounds, for the agent that writes it and the coordinator that reads it.
 *
 * <p>{@code key} is relative to the thread ({@code <agent>/<nnn>-<tool>}), {@code bytes} is the
 * size of the result and {@code rows} its row count, -1 when unknown.
 */
public record UnreadResult(String key, String tool, long bytes, int rows) {

    /** The metadata field of a signal that lists them. A signal without it says nothing about them. */
    public static final String METADATA_KEY = "unreadResults";
    public static final String KEY_FIELD = "key";
    public static final String TOOL_FIELD = "tool";
    public static final String BYTES_FIELD = "bytes";
    /** Absent when the row count is unknown. */
    public static final String ROWS_FIELD = "rows";

    /** The most entries one signal lists. */
    public static final int MAX_ENTRIES = 64;
    /** The longest key an entry may have. */
    public static final int MAX_KEY_CHARS = 256;
    /** The longest tool name an entry may have. */
    public static final int MAX_TOOL_CHARS = 128;

    /** The metadata value for {@code unread}: at most {@link #MAX_ENTRIES} plain maps, so no type needs registering. */
    public static List<Map<String, Object>> toMetadata(List<UnreadResult> unread) {
        return unread.stream().limit(MAX_ENTRIES).map(UnreadResult::toMap).toList();
    }

    private Map<String, Object> toMap() {
        var map = new LinkedHashMap<String, Object>();
        map.put(KEY_FIELD, key);
        map.put(TOOL_FIELD, tool);
        map.put(BYTES_FIELD, bytes);
        if (rows >= 0) {
            map.put(ROWS_FIELD, rows);
        }
        return map;
    }
}
