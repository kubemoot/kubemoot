package ai.kubemoot.agent.chat;

import java.util.List;

/**
 * What an agent's tool calls came to in one turn, counted by the runtime: the proof of whether its
 * tools worked, which the agent's own words are not. {@code errors} holds one "tool: error text"
 * for each call that returned an error, with the whole text, so a cause at its end can be read.
 * {@code unread} holds the stored results the discussion does not hold ({@link UnreadResult}).
 */
public record ToolOutcome(int calls, List<String> errors, List<UnreadResult> unread) {

    public ToolOutcome {
        errors = List.copyOf(errors);
        unread = unread == null ? List.of() : List.copyOf(unread);
    }

    /** An outcome with no unread result. */
    public ToolOutcome(int calls, List<String> errors) {
        this(calls, errors, List.of());
    }

    /** True when at least one call returned something other than an error. */
    public boolean anyCallSucceeded() {
        return calls > errors.size();
    }
}
