package ai.kubemoot.agent.modelserver;

import java.util.ArrayList;
import java.util.Comparator;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Set;

/**
 * The models the servers offer now, and the model a call is bound to when its configured one is
 * not among them. An agent declares needs and Kubemoot picks the model per call from what the
 * servers actually offer: a configured model name that no ready server has, or none at all, is
 * never what a call uses. The call goes to the best available model (the largest, as the operator
 * ranks when nothing else is measured), and placement and the quality blend take it from there.
 */
public final class AvailableModels {

    /** What the runtime holds when the operator has bound no model to the agent. */
    public static final String UNSET = "unset";

    private AvailableModels() {}

    /** True when the agent was configured with a real model name. */
    public static boolean isDeclared(String configured) {
        return configured != null && !configured.isBlank() && !UNSET.equals(configured);
    }

    /**
     * The models the ready servers offer, the best first: the largest by the size in its name, the
     * name breaking a tie. Empty when no ready server offers a model.
     */
    public static List<String> offered(List<ServerState> states) {
        Set<String> names = new LinkedHashSet<>();
        for (ServerState s : states) {
            if (s.ready()) {
                addModelsOf(s, names);
            }
        }
        List<String> ordered = new ArrayList<>(names);
        ordered.sort(Comparator.comparingLong(KvCacheEstimator::estimateColdOccupancyMiB).reversed()
                .thenComparing(Comparator.naturalOrder()));
        return ordered;
    }

    private static void addModelsOf(ServerState s, Set<String> names) {
        if (s.loadedModels() != null) {
            s.loadedModels().stream().filter(s::offers).forEach(names::add);
        }
        if (s.availableModelFootprintsMiB() != null) {
            s.availableModelFootprintsMiB().keySet().stream().filter(s::offers).forEach(names::add);
        }
    }

    /**
     * The model a call is bound to: {@code configured} when it is declared and a ready server has
     * it, otherwise the best model the servers offer; {@code configured} itself when the servers'
     * state is unknown (empty) or they offer nothing, so the refusal names what was asked for.
     */
    public static String bound(String configured, List<ServerState> states) {
        if (states == null || states.isEmpty()) {
            return configured;
        }
        if (isDeclared(configured) && states.stream().anyMatch(s -> s.ready() && s.hasModel(configured))) {
            return configured;
        }
        return offered(states).stream().findFirst().orElse(configured);
    }
}
