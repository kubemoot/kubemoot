package kubemoot.ai.mcpgateway.service;

import java.util.Set;

/**
 * A verified caller of the gateway and what it may use. {@code subject} is the Kubernetes user name
 * of its ServiceAccount, {@code scope} the tools it may call, {@code folders} the
 * {@code namespace/crew/} parts of the discussion folders it may name, and {@code operator} is true
 * for the operator, which its admin token identifies.
 */
public record Caller(String subject, CallerScope scope, Set<String> folders, boolean operator) {

    public Caller {
        folders = Set.copyOf(folders);
    }

    /** A caller nothing vouches for: it may use no tool and name no folder. */
    public static Caller nobody() {
        return new Caller("", CallerScope.none(), Set.of(), false);
    }
}
