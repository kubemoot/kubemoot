package kubemoot.ai.mcpgateway.service;

import java.util.Set;

/**
 * A verified caller of the gateway and what it may use. {@code subject} is the Kubernetes user name
 * of its ServiceAccount, {@code scope} the tools it may call, {@code folders} the
 * {@code namespace/crew/} parts of the discussion folders it may name, and {@code operator} is true
 * for the operator, which its admin token identifies. {@code metaTools} names the gateway's own tools
 * the caller may use, or is null for a caller that may use each of them (an agent, the operator).
 */
public record Caller(String subject, CallerScope scope, Set<String> folders, boolean operator, Set<String> metaTools) {

    public Caller {
        folders = Set.copyOf(folders);
        metaTools = metaTools == null ? null : Set.copyOf(metaTools);
    }

    /** A caller that may use each of the gateway's own tools. */
    public Caller(String subject, CallerScope scope, Set<String> folders, boolean operator) {
        this(subject, scope, folders, operator, null);
    }

    /** Whether the caller may use the gateway's own tool of that name. */
    public boolean mayUseMeta(String tool) {
        return metaTools == null || metaTools.contains(tool);
    }

    /** A caller nothing vouches for: it may use no tool and name no folder. */
    public static Caller nobody() {
        return new Caller("", CallerScope.none(), Set.of(), false, Set.of());
    }
}
