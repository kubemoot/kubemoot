package ai.kubemoot.agent.modelserver;

import ai.kubemoot.agent.modelserver.CallPlanner.Placement;
import ai.kubemoot.agent.modelserver.CallPlanner.PlacementRequest;
import ai.kubemoot.agent.modelserver.PlacementSurvey.Survey;
import ai.kubemoot.agent.modelserver.PlacementSurvey.Surveyed;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Optional;
import java.util.function.Supplier;

/**
 * The learned placement policy: places each call where it is predicted to finish
 * soonest, from what the servers' models were measured to cost (calibration, and
 * the observed speed of crew calls since; {@link ModelSpeed}).
 *
 * <p>Predicted completion of an option is the wait for a slot, plus the load time
 * when the model is cold there, plus the prompt over the prompt speed, plus the
 * expected output over the generation speed. A fast accelerator therefore wins by
 * default, and a slower server (a CPU) only when the fast ones are busy enough
 * that it finishes first; no rule names a call type or a server.</p>
 *
 * <p>Quality decides first and speed second. The request's acceptable models are the
 * crew's model and the alternatives the ranking holds within the quality margin of the
 * best, so every one meets what the agent needs; among them the option predicted to finish
 * soonest wins, the crew's model on a tie. A model already resident therefore beats a
 * marginally better one that has to be loaded, and a slower device wins a light call only
 * when it finishes sooner. {@link SwitchGuard} adds the thrash guard: a switch is chosen
 * only when its saving over the calls expected in the near term exceeds its cost, and the
 * placed call's reason says so.</p>
 *
 * <p>It has no opinion, and the fallback places the call, when any option of the crew's
 * model is unmeasured (an unmeasured server is never guessed fast or slow; an unmeasured
 * alternative is left out), when its choice has to wait for a slot (the fallback weighs
 * queueing against unloading idle models), or when another call takes the chosen slot or
 * load first. A cold load yields to a load of the same model already in progress anywhere,
 * so concurrent calls still converge on one copy.</p>
 *
 * <p>The wait for a slot comes from the server's recent call time, which reflects
 * real output lengths; the generation term plans a fixed output length
 * ({@link #EXPECTED_OUTPUT_TOKENS}) for every option, so options compare by speed.</p>
 */
public class LearnedPlacement implements PlacementPolicy {

    private static final Logger log = LoggerFactory.getLogger(LearnedPlacement.class);

    /**
     * Output tokens a call is planned to generate when nothing is known of what the
     * agent's calls generate. Every option of a call is planned with the same length,
     * so it scales the generation term evenly and the ranking follows each server's
     * generation speed.
     */
    static final long EXPECTED_OUTPUT_TOKENS = 256;

    /** Where the learned policy would run a call, and why. Proposing claims nothing. */
    public record Proposal(String model, String server, String reason) {}

    /** An option with its prediction. */
    record Ranked(String model, ServerSelector.Option option, Prediction prediction) {}

    /** The predicted seconds to finish, by part. */
    public record Prediction(double queue, double load, double prompt, double generate) {
        /** Seconds to finish: every part. */
        public double total() {
            return queue + load + prompt + generate;
        }

        String explain() {
            return String.format(Locale.ROOT, "predicted %.1fs (wait %.1f, load %.1f, prompt %.1f, generate %.1f)",
                    total(), queue, load, prompt, generate);
        }
    }

    private final PlacementPolicy fallback;
    private final ServerSelector selector;
    private final Supplier<Map<String, ModelDemand>> demand;

    /**
     * {@code fallback} places every call this policy has no opinion on or cannot
     * claim; {@code selector} sees and claims servers. A null selector gives a
     * policy with no opinion.
     */
    public LearnedPlacement(PlacementPolicy fallback, ServerSelector selector) {
        this(fallback, selector, null);
    }

    /**
     * {@code demand} gives the near-term demand per model the thrash guard weighs a switch
     * against (the shared demand board's snapshot); null weighs a switch by the one call.
     */
    public LearnedPlacement(PlacementPolicy fallback, ServerSelector selector,
                            Supplier<Map<String, ModelDemand>> demand) {
        this.fallback = fallback;
        this.selector = selector;
        this.demand = demand;
    }

    /** A policy with no opinion of its own: every call goes to {@code fallback}. */
    public LearnedPlacement(PlacementPolicy fallback) {
        this(fallback, null);
    }

    @Override
    public PlacementMode mode() {
        return PlacementMode.LEARNED;
    }

    /** Where this policy would place the call, without claiming anything; empty with no opinion. */
    public Optional<Proposal> propose(PlacementRequest request) {
        return best(request).map(r -> new Proposal(r.model(), r.option().server().name(), r.prediction().explain()));
    }

    @Override
    public Optional<Placement> place(PlacementRequest request) {
        Optional<Survey> survey = PlacementSurvey.of(selector, request);
        Optional<SwitchGuard.Choice> chosen = survey.flatMap(this::choose);
        Optional<SwitchGuard.Choice> choice = chosen.filter(c -> c.pick().option().startsNow());
        if (choice.isEmpty()) {
            return placeByFallback(request, survey, chosen.map(SwitchGuard.Choice::note).orElse(""));
        }
        Surveyed r = choice.get().pick();
        long fp = request.footprint().applyAsLong(r.model());
        Optional<Pick> pick = selector.pickAndClaimOn(r.server(), startOf(r.option()), r.model(),
                fp, request.kv().applyAsLong(r.model()), request.promptTokens());
        if (pick.isEmpty()) {
            log.debug("Learned choice {} on {} was taken; the fallback places the call", r.model(), r.server());
            return placeByFallback(request, survey, "");
        }
        Prediction prediction = r.prediction().orElseThrow();
        log.info("Learned placement: {} on {}, {}", r.model(), r.server(), prediction.explain());
        return Optional.of(new Placement(pick.get(), r.model(), fp, List.of(),
                PlacementDecisions.learned(r, survey.orElseThrow(), choice.get().note())));
    }

    /** The fallback's placement, explained with what this policy thought of the call. */
    private Optional<Placement> placeByFallback(PlacementRequest request, Optional<Survey> survey, String guardNote) {
        return fallback.place(request).map(p -> PlacementDecisions.explained(p, survey, PlacementMode.LEARNED, guardNote));
    }

    /** True when a switch is weighed against the shared demand; for tests of how the policy is built. */
    boolean weighsDemand() {
        return demand != null;
    }

    /** How the call starts on an option it can start on now. */
    static ServerSelector.Start startOf(ServerSelector.Option o) {
        return o.warm() ? ServerSelector.Start.SLOT : ServerSelector.Start.LOAD;
    }

    /**
     * The soonest-finishing option of the first model, in the request's order, that
     * has any option: empty when that model has an unmeasured option, when none of
     * its options is on a server that has it, or when no model has an option.
     */
    Optional<Ranked> best(PlacementRequest request) {
        return PlacementSurvey.of(selector, request).flatMap(this::choose)
                .map(c -> new Ranked(c.pick().model(), c.pick().option(), c.pick().prediction().orElseThrow()));
    }

    /** The option to place on, after the thrash guard; empty with no opinion. */
    private Optional<SwitchGuard.Choice> choose(Survey survey) {
        return survey.contenders().flatMap(c -> SwitchGuard.choose(c, demand == null ? Map.of() : demand.get()));
    }

    /**
     * The predicted completion of {@code model} on the option; empty when the
     * server's speeds for it are unknown, or the model is cold there and its load
     * time is unknown, so an unmeasured server is never guessed fast.
     */
    static Optional<Prediction> predict(ServerSelector.Option o, String model, long promptTokens) {
        return predict(o, model, promptTokens, 0L);
    }

    /**
     * {@link #predict(ServerSelector.Option, String, long)} for a call expected to
     * generate {@code outputTokens} (0 plans {@link #EXPECTED_OUTPUT_TOKENS}). On a
     * server with a free slot, other calls sharing it slow this one down: the model's
     * load factor for the calls it would run among stretches the prompt and the
     * generation, and the stretch is counted in the wait. A server without a free
     * slot makes the call wait instead, which the wait already covers.
     */
    static Optional<Prediction> predict(ServerSelector.Option o, String model, long promptTokens, long outputTokens) {
        Optional<ModelSpeed> speed = o.server().speedOf(model);
        if (speed.isEmpty() || speed.get().generateSpeed() <= 0 || speed.get().promptTokensPerSecond() <= 0) {
            return Optional.empty();
        }
        ModelSpeed s = speed.get();
        Optional<Double> loadSeconds = o.warm() ? Optional.of(0.0) : o.server().loadSeconds(model);
        if (loadSeconds.isEmpty()) {
            // A cold model whose load time is unknown is not guessed free.
            return Optional.empty();
        }
        double load = loadSeconds.get();
        double prompt = Math.max(promptTokens, 0L) / (double) s.promptTokensPerSecond();
        double generate = (outputTokens > 0 ? outputTokens : EXPECTED_OUTPUT_TOKENS) / (double) s.generateSpeed();
        double sharing = o.freeSlot() ? (prompt + generate) * (s.slowdown(o.activeCalls() + 1L) - 1.0) : 0.0;
        return Optional.of(new Prediction(Math.max(o.waitSeconds(), 0.0) + sharing, load, prompt, generate));
    }
}
