package ai.kubemoot.agent.modelserver;

/** The {@link EngineFit} for a server's engine type. */
public final class EngineFits {

    private EngineFits() {}

    /**
     * Ollama's fit when the type is absent or {@code ollama} (servers published before
     * the type was), else the served-model fit, which holds for any OpenAI-compatible
     * server that reserves its memory at start. Agrees with {@link ChatEngines#isOllama}
     * and {@link ServerSelector#driverFor} on which engines are Ollama.
     */
    public static EngineFit forType(String type) {
        return ChatEngines.isOllama(type) ? OllamaFit.INSTANCE : ServedModelFit.INSTANCE;
    }

    /**
     * The footprint a placement request carries for {@code model}, given the footprint
     * {@code reportedMiB} that servers report (zero when none does). A model that only
     * servers whose engine reserved its memory at start host has none to report and
     * needs none; it carries the ticket marker, because a zero footprint leaves every
     * server out of placement.
     */
    public static long placementFootprintMiB(java.util.List<ServerState> states, String model, long reportedMiB) {
        if (reportedMiB > 0 || states == null || states.stream().noneMatch(p -> p.hostsWithoutMemoryBudget(model))) {
            return reportedMiB;
        }
        return ServedModelFit.TICKET_MARKER_MIB;
    }

    /** What servers report for {@code model}: the largest footprint any of them publishes; zero when none does. */
    public static long observedFootprintMiB(java.util.List<ServerState> states, String model) {
        return states.stream().mapToLong(p -> p.coldLoadFootprintMiB(model)).filter(f -> f > 0L).max().orElse(0L);
    }

    /**
     * A model's cold-load occupancy: what servers report, else the estimate from the parameter count in its
     * name; zero only when no server reports it and the name gives no size.
     */
    public static long occupancyMiB(java.util.List<ServerState> states, String model) {
        long observed = observedFootprintMiB(states, model);
        return observed > 0 ? observed : KvCacheEstimator.estimateColdOccupancyMiB(model);
    }

    /**
     * The footprint a placement request carries for {@code model}: for the {@code preferred} model its
     * occupancy, for any other what servers report, then the ticket marker for a model only an engine that
     * reserves its memory at start hosts. The one resolution the agent runtime and the placement service share.
     */
    public static long resolvedFootprintMiB(java.util.List<ServerState> states, String model, String preferred) {
        long fp = model.equals(preferred) ? occupancyMiB(states, model) : observedFootprintMiB(states, model);
        return placementFootprintMiB(states, model, fp);
    }
}
