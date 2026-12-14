package kubemoot.ai.mcpgateway.service;

/** Which tools one caller may use: what the gateway's search and load tools show it. */
@FunctionalInterface
public interface CallerScope {

    /** Whether the caller may use the tool, named as its server offers it. */
    boolean allows(String server, String tool);

    /** Every tool: no tool gateway stands in front, so nothing says who is calling. */
    static CallerScope unrestricted() {
        return new CallerScope() {
            @Override
            public boolean allows(String server, String tool) {
                return true;
            }

            @Override
            public boolean isUnrestricted() {
                return true;
            }
        };
    }

    /** No tool: a caller nothing vouches for. */
    static CallerScope none() {
        return (server, tool) -> false;
    }

    /** Whether this scope shows every tool, so a search need not look past its limit. */
    default boolean isUnrestricted() {
        return false;
    }
}
