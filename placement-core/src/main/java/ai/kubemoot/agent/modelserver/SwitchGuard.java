package ai.kubemoot.agent.modelserver;

import ai.kubemoot.agent.modelserver.PlacementSurvey.Surveyed;

import java.util.Comparator;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Optional;

/**
 * The thrash guard of the learned policy: a model switch on an accelerator is chosen only
 * when it pays for itself.
 *
 * <p>The soonest contender of a call may need a model that is not resident on its server
 * while another contender is resident somewhere. Its predicted time already counts the
 * load for this call; this guard also counts what the switch costs the calls after it.
 * It compares, in seconds and from measured state only:</p>
 * <ul>
 *   <li><b>saving</b>: how much sooner each call finishes on the switched option than on the
 *       resident one, without the one-time load, times the calls expected of the switched
 *       model in the near term: this call plus {@link ModelDemand#expectedReloads()}
 *       (its waiters, intents and recent use), so waiting calls make a switch pay;</li>
 *   <li><b>cost</b>: the load of the switched model, plus the time to bring back each model the
 *       server would give up, weighted by the chance a call for it is expected
 *       (at most 1 per model).</li>
 * </ul>
 * <p>A switch whose saving does not exceed its cost is not made: the resident option
 * is kept and the reason says so. With nothing resident among the contenders there is no
 * choice to guard and the soonest wins.</p>
 */
final class SwitchGuard {

    private SwitchGuard() {}

    /** The chosen option and, when the guard decided, why. */
    record Choice(Surveyed pick, String note) {}

    /** The option to place on among {@code contenders}; empty when there are none. */
    static Optional<Choice> choose(List<Surveyed> contenders, Map<String, ModelDemand> demand) {
        Optional<Surveyed> soonest = soonestOf(contenders, false);
        if (soonest.isEmpty() || soonest.get().option().warm()) {
            return soonest.map(s -> new Choice(s, ""));
        }
        Optional<Surveyed> resident = soonestOf(contenders, true);
        if (resident.isEmpty()) {
            return soonest.map(s -> new Choice(s, ""));
        }
        return Optional.of(weigh(soonest.get(), resident.get(), demand));
    }

    /**
     * The soonest contender. A switch (a cold option) is a candidate only when it can start
     * now: an option that has to wait for a slot cannot be switched to by this call.
     */
    private static Optional<Surveyed> soonestOf(List<Surveyed> contenders, boolean residentOnly) {
        return contenders.stream()
                .filter(s -> residentOnly ? s.option().warm() : (s.option().warm() || s.option().startsNow()))
                .min(Comparator.comparingDouble(SwitchGuard::total));
    }

    private static double total(Surveyed s) {
        return s.prediction().orElseThrow().total();
    }

    private static Choice weigh(Surveyed switched, Surveyed resident, Map<String, ModelDemand> demand) {
        LearnedPlacement.Prediction p = switched.prediction().orElseThrow();
        double perCall = total(resident) - (p.total() - p.load());
        // This call, and the calls that wait for the switched model or are expected of it, so a
        // model that is rarely used is still loaded once enough calls are waiting for it.
        double calls = 1.0 + expected(demand, switched.model());
        double saving = perCall * calls;
        double cost = p.load() + returnCost(switched, demand);
        String figures = String.format(Locale.ROOT, "saves %.1fs over ~%.1f calls against a %.1fs switch", saving, calls, cost);
        if (saving > cost) {
            return new Choice(switched, "switch to " + switched.model() + " pays: " + figures);
        }
        return new Choice(resident, "kept " + resident.model() + " resident: switching to " + switched.model()
                + " " + figures.replace("saves", "would save"));
    }

    /** Seconds to bring back what the switched server gives up, weighted by the demand for it. */
    private static double returnCost(Surveyed switched, Map<String, ModelDemand> demand) {
        ServerState server = switched.option().server();
        if (server.loadedModels() == null) {
            return 0.0;
        }
        double cost = 0.0;
        for (String loaded : server.loadedModels()) {
            if (!loaded.equals(switched.model())) {
                cost += Math.min(1.0, expected(demand, loaded)) * server.loadSeconds(loaded).orElse(0.0);
            }
        }
        return cost;
    }

    private static double expected(Map<String, ModelDemand> demand, String model) {
        return demand == null ? 0.0 : demand.getOrDefault(model, ModelDemand.NONE).expectedReloads();
    }
}
