package ai.kubemoot.agent;

import ai.kubemoot.agent.config.AgentProperties;

/** Shared defaults for anonymous AgentProperties stubs in unit tests. */
public final class TestStubs {

    private TestStubs() {}

    /** Default crew memory config. */
    public static AgentProperties.Memory memory() {
        return new AgentProperties.Memory() {
            @Override public boolean enabled() { return true; }
            @Override public int injectLimit() { return 8; }
            @Override public boolean personScopeEnabled() { return false; }
            @Override public boolean mootRead() { return true; }
            @Override public Store store() { return storeUnset(); }
        };
    }

    /** The Moot store settings with no URL, as they default. */
    public static AgentProperties.Memory.Store storeUnset() {
        return new AgentProperties.Memory.Store() {
            @Override public java.util.Optional<String> url() { return java.util.Optional.empty(); }
            @Override public String tokenFile() { return "/var/run/secrets/kubemoot/moot-store/token"; }
            @Override public int timeoutMillis() { return 5000; }
        };
    }

    /** Default scheduler config: the algorithm places calls. */
    public static AgentProperties.Scheduler scheduler() {
        return () -> "algorithm";
    }
}
