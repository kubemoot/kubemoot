package ai.kubemoot.agent.modelserver;

import ai.kubemoot.agent.modelserver.ModelCandidates.Candidate;

import java.util.ArrayList;
import java.util.Comparator;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Optional;
import java.util.Set;
import java.util.function.BiFunction;
import java.util.function.Function;
import java.util.function.Predicate;

/**
 * Blends what fitness runs measured about a model build with the operator's size score,
 * at call time, for the call's kind of work.
 *
 * <p>The size score is a guess; the measured score is {@code right / count} of the
 * build's results for the kind of work, scaled to the size score's range (0 up to the
 * highest size score among the candidates). The blend is
 * {@code (1 - weight) * size + weight * measured} with
 * {@code weight = min(1, count / minResults)}, so evidence takes over fully at
 * {@code minResults} results and a build with none keeps its size score.</p>
 *
 * <p>Only models an available server hosts are candidates. A build that is absent keeps
 * its evidence, because evidence is kept by build and never by server, so the next best
 * available build is used and a returning build's evidence applies at once. Every
 * candidate has a reason: {@code review-measured+35 (n=12)}, {@code size+50 (no evidence)},
 * or {@code explore} for a pick made to gather evidence.</p>
 */
public final class QualityBlend {

    /** The kinds of work whose calls a peer reviews, so a build with little evidence may be tried on them. */
    public static final Set<String> EXPLORABLE = Set.of(AgentWork.GATHER, AgentWork.CALCULATE);

    /** The reason of a model picked to gather evidence. */
    public static final String EXPLORE = "explore";

    private QualityBlend() {}

    /** How many results a build has for a kind of work, and how many were right. */
    public record Evidence(long count, long right) {}

    /** The policy's settings: results at which evidence fully replaces size, and the exploration rate. */
    public record Settings(long minResults, double exploreRate) {
        public static final long DEFAULT_MIN_RESULTS = 10L;
        public static final double DEFAULT_EXPLORE_RATE = 0.05;

        public Settings {
            minResults = Math.max(1L, minResults);
            exploreRate = Double.isNaN(exploreRate) ? 0.0 : Math.min(1.0, Math.max(0.0, exploreRate));
        }
    }

    /**
     * What scoring one call needs: its kind of work, which models an available server
     * hosts, which build serves each, the evidence kept for a build, the settings, and
     * whether this call is the one in the exploration draw.
     */
    public record Scoring(String work, Predicate<String> available, Function<String, Optional<String>> buildOf,
                          BiFunction<String, String, Optional<Evidence>> evidence, long minResults, boolean explore) {}

    /**
     * The scored pool: the available candidates with their blended scores, the reason
     * of each, and whether any has evidence (otherwise size decides and nothing changes).
     */
    public record Outcome(List<Candidate> pool, Map<String, String> reasons, boolean active) {}

    /** Scores the available candidates of {@code ranked} for the call. */
    public static Outcome score(List<Candidate> ranked, Scoring s) {
        List<Candidate> available = ranked.stream().filter(c -> s.available().test(c.model())).toList();
        List<Candidate> basis = available.isEmpty() ? ranked : available;
        long scale = basis.stream().mapToLong(Candidate::score).max().orElse(0L);
        List<Candidate> pool = new ArrayList<>();
        Map<String, String> reasons = new LinkedHashMap<>();
        boolean active = false;
        for (Candidate c : basis) {
            Optional<Evidence> e = evidenceOf(c.model(), s);
            long blended = blend(c.score(), scale, e, s);
            pool.add(new Candidate(c.model(), blended));
            reasons.put(c.model(), reason(c.score(), blended, scale, e, s));
            active |= e.isPresent() && e.get().count() > 0;
        }
        return new Outcome(List.copyOf(pool), reasons, active && !available.isEmpty());
    }

    private static Optional<Evidence> evidenceOf(String model, Scoring s) {
        return s.buildOf().apply(model).flatMap(b -> s.evidence().apply(b, s.work())).filter(e -> e.count() > 0);
    }

    static double weight(Evidence e, long minResults) {
        return Math.min(1.0, (double) e.count() / Math.max(1L, minResults));
    }

    private static long measured(Evidence e, long scale) {
        return Math.round(scale * (double) e.right() / e.count());
    }

    private static long blend(long size, long scale, Optional<Evidence> e, Scoring s) {
        if (e.isEmpty()) {
            return size;
        }
        double w = weight(e.get(), s.minResults());
        return Math.round((1.0 - w) * size + w * measured(e.get(), scale));
    }

    private static String reason(long size, long blended, long scale, Optional<Evidence> e, Scoring s) {
        if (e.isEmpty()) {
            return "size+" + size + " (no evidence)";
        }
        long n = e.get().count();
        if (n >= s.minResults()) {
            return s.work() + "-measured+" + measured(e.get(), scale) + " (n=" + n + ")";
        }
        return s.work() + "-blend+" + blended + " (n=" + n + " of " + s.minResults() + ")";
    }

    /**
     * The model to try for the evidence it would add: the best-scored available model, other
     * than the one the ranking already picked, with fewer than {@code minResults} results, for
     * a call that is in the exploration draw and does a kind of work a peer reviews. It does
     * not need any model to have evidence, so exploration also runs at cold start, when it is
     * how a build gets its first results. Null when the call may not explore or no other
     * available model has too little evidence.
     */
    public static String exploreTarget(List<Candidate> pool, Scoring s, String picked) {
        if (!s.explore() || !EXPLORABLE.contains(s.work())) {
            return null;
        }
        return pool.stream()
                .filter(c -> !c.model().equals(picked) && s.available().test(c.model()))
                .filter(c -> evidenceOf(c.model(), s).map(e -> e.count() < s.minResults()).orElse(true))
                .max(Comparator.comparingLong(Candidate::score))
                .map(Candidate::model).orElse(null);
    }
}
