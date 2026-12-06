package ai.kubemoot.agent.modelserver;

import ai.kubemoot.agent.logging.LogContent;
import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

import java.util.ArrayList;
import java.util.Comparator;
import java.util.List;
import java.util.Map;
import java.util.Optional;
import java.util.function.ToLongFunction;

/**
 * The ranked candidate models the operator publishes for a phase
 * ({@code KUBEMOOT_MODEL_CANDIDATES_MULLING}, a JSON list of
 * {@code {"model": "...", "score": N}}, the bound model first). {@code score} is
 * the model's quality score under the crew's scheduling policy: the sum of the
 * matching {@code prefer} weights and the {@code qualityBias} (model size) and
 * ability contribution.
 *
 * <p>The per-call pick uses {@link #warmAlternatives} to decide which other
 * models may replace the bound model when one of them is already warm with room:
 * only models whose score is within the quality tolerance of the bound model's
 * score qualify, so a crew that asks for quality does not drop to a much weaker
 * model to save a load.</p>
 */
public final class ModelCandidates {

    private static final Logger log = LoggerFactory.getLogger(ModelCandidates.class);

    /**
     * One published candidate: its model, its score, and the capabilities the crew's scheduling
     * rule requires that it lacks (empty when it has them all). A candidate with fewer missing
     * capabilities always ranks before one with more, whatever their scores: see {@link #bestTier}.
     */
    public record Candidate(String model, long score, List<String> unmet, String size) {
        public Candidate {
            unmet = unmet == null ? List.of() : List.copyOf(unmet);
            size = size == null ? "" : size;
        }

        /** A candidate of no known size class. */
        public Candidate(String model, long score, List<String> unmet) {
            this(model, score, unmet, "");
        }

        /** A candidate that lacks nothing. */
        public Candidate(String model, long score) {
            this(model, score, List.of(), "");
        }

        /** This candidate with another score, its missing capabilities and size class kept. */
        Candidate withScore(long newScore) {
            return new Candidate(model, newScore, unmet, size);
        }
    }

    /**
     * The candidates that lack the fewest capabilities: the tier a call may use. A model that
     * meets more of what the crew asked for is never passed over for one that scores higher
     * but meets less. This is the runtime's half of the rule the operator applies when it
     * orders the list; testdata/degraded-candidates.json holds the cases both sides read.
     */
    public static List<Candidate> bestTier(List<Candidate> candidates) {
        int fewest = candidates.stream().mapToInt(c -> c.unmet().size()).min().orElse(0);
        return candidates.stream().filter(c -> c.unmet().size() == fewest).toList();
    }

    /** The capabilities the crew asked for that {@code model} lacks; empty when it lacks none or is not listed. */
    public List<String> unmetOf(String model) {
        return ranked.stream().filter(c -> c.model().equals(model)).findFirst()
                .map(Candidate::unmet).orElse(List.of());
    }

    /**
     * The models one call may use: the one to place first and the others that may
     * stand in for it, best first.
     */
    public record Ranking(String preferred, List<String> alternatives, Map<String, String> reasons) {
        public Ranking {
            reasons = Map.copyOf(reasons);
        }

        /** A ranking that says nothing of why a model was chosen. */
        public Ranking(String preferred, List<String> alternatives) {
            this(preferred, alternatives, Map.of());
        }

        /** Why the model was chosen: its quality reason, or empty when none is known. */
        public String reasonFor(String model) {
            return reasons.getOrDefault(model, "");
        }

        /**
         * This ranking limited to the models {@code available} now (a ready server has them). The
         * published candidates are what the crew's catalog lists, ready or not, so a ranking read
         * from them can name a model only an unready server holds. The call never takes such a
         * model: it degrades to the best available one, and with none, to {@code bound}, the model
         * the servers' state chose, so a refusal names what is missing and a ready server is used.
         * The degradation is never silent: it is logged and recorded as the chosen model's reason,
         * which travels to the call's model reason in the turn's stats and trace.
         */
        public Ranking onlyAvailable(java.util.function.Predicate<String> available, String bound) {
            List<String> all = acceptable();
            List<String> kept = all.stream().filter(available).toList();
            List<String> dropped = all.stream().filter(m -> !available.test(m)).toList();
            String chosen = kept.isEmpty() ? bound : kept.get(0);
            if (dropped.isEmpty()) {
                return kept.isEmpty() ? new Ranking(bound, List.of(), reasons) : this;
            }
            String note = "degraded: " + String.join(", ", dropped) + " not on a ready server, " + chosen + " used";
            log.info("Model {}: {}", chosen, note);
            Map<String, String> why = new java.util.HashMap<>(reasons);
            why.merge(chosen, note, (had, added) -> had.isEmpty() ? added : had + "; " + added);
            return kept.isEmpty() ? new Ranking(bound, List.of(), why)
                    : new Ranking(chosen, kept.subList(1, kept.size()), why);
        }

        /** The preferred model, then the alternatives. */
        public List<String> acceptable() {
            List<String> all = new ArrayList<>();
            all.add(preferred);
            all.addAll(alternatives);
            return all;
        }
    }

    private final List<Candidate> ranked;

    public ModelCandidates(List<Candidate> ranked) {
        this.ranked = List.copyOf(ranked);
    }

    /** No candidates: the bound model is the only choice. */
    public static ModelCandidates none() {
        return new ModelCandidates(List.of());
    }

    /**
     * Parses the operator's JSON list. Uses tree navigation (record
     * deserialization fails silently in GraalVM native). An absent, blank, or
     * malformed value yields {@link #none()}; entries without a model are skipped.
     */
    public static ModelCandidates parse(Optional<String> json, ObjectMapper mapper) {
        if (json.isEmpty() || json.get().isBlank()) {
            return none();
        }
        try {
            JsonNode root = mapper.readTree(json.get());
            List<Candidate> out = new ArrayList<>();
            if (root.isArray()) {
                root.forEach(n -> addCandidate(n, out));
            }
            return new ModelCandidates(out);
        } catch (Exception e) {
            log.warn("Ignoring unreadable model candidates: {}", LogContent.reason(e));
            return none();
        }
    }

    private static void addCandidate(JsonNode n, List<Candidate> out) {
        String model = n.path("model").asText("");
        if (!model.isBlank()) {
            List<String> unmet = new ArrayList<>();
            n.path("unmet").forEach(u -> unmet.add(u.asText()));
            out.add(new Candidate(model, n.path("score").asLong(0L), unmet, n.path("size").asText("")));
        }
    }

    /** The published list, best first. */
    public List<Candidate> ranked() {
        return ranked;
    }

    /**
     * The other models worth using instead of {@code preferred} when one is warm
     * with room: every candidate except the preferred model whose score is at
     * least {@code preferredScore - tolerance}, highest score first. Empty when
     * the preferred model is not in the list.
     */
    public List<String> warmAlternatives(String preferred, long tolerance) {
        Optional<Candidate> pref = ranked.stream().filter(c -> c.model().equals(preferred)).findFirst();
        if (pref.isEmpty()) {
            return List.of();
        }
        long floor = pref.get().score() - Math.max(0L, tolerance);
        int missing = pref.get().unmet().size();
        return ranked.stream()
                .filter(c -> !c.model().equals(preferred) && c.score() >= floor && c.unmet().size() <= missing)
                .sorted(Comparator.comparingLong(Candidate::score).reversed())
                .map(Candidate::model)
                .distinct()
                .toList();
    }

    /**
     * Ranks the candidates for one call. With {@code preferFaster} points and at least
     * one measured speed, each candidate's score is raised by {@code preferFaster}
     * times its measured speed over the fastest candidate's, and the call prefers the
     * best of the raised scores (the bound model on a tie); the tolerance applies to
     * the raised scores. A candidate with no measured speed gets no points: it is never
     * guessed fast or slow. With {@code preferFaster} 0, no measured speed, or a bound
     * model that is not listed, the bound model stays preferred and the alternatives are
     * {@link #warmAlternatives}, as before.
     *
     * @param speedOf measured generation speed of a model, tokens per second; 0 when
     *                not measured
     */
    public Ranking rank(String bound, long tolerance, long preferFaster, ToLongFunction<String> speedOf) {
        return SizeClassGuard.apply(rankByScore(bound, tolerance, preferFaster, speedOf), ranked, null);
    }

    private Ranking rankByScore(String bound, long tolerance, long preferFaster, ToLongFunction<String> speedOf) {
        Optional<Candidate> boundEntry = ranked.stream().filter(c -> c.model().equals(bound)).findFirst();
        long fastest = ranked.stream().mapToLong(c -> speedOf.applyAsLong(c.model())).max().orElse(0L);
        if (boundEntry.isEmpty() || preferFaster <= 0 || fastest <= 0) {
            return new Ranking(bound, warmAlternatives(bound, tolerance));
        }
        return rankPool(ranked, bound, tolerance, preferFaster, speedOf);
    }

    /**
     * {@link #rank(String, long, long, ToLongFunction)} with the call's measured quality
     * blended in: see {@link QualityBlend}. With no {@code scoring}, or when no available
     * candidate has evidence, size decides and the ranking is the one above, with the
     * reasons added (and a call in the exploration draw may still try another model). With evidence, only available models are candidates, each scored
     * by its blend, and a call that is in the exploration draw may try the best-scored
     * model with too little evidence.
     */
    public Ranking rank(String bound, long tolerance, long preferFaster, ToLongFunction<String> speedOf,
                        QualityBlend.Scoring scoring) {
        if (scoring == null) {
            return rank(bound, tolerance, preferFaster, speedOf);
        }
        List<Candidate> tier = tierOf(ranked, scoring);
        QualityBlend.Outcome q = QualityBlend.score(tier, scoring);
        Ranking scored = q.active()
                ? rankPool(q.pool(), bound, tolerance, preferFaster, speedOf)
                : rankByScore(bound, tolerance, preferFaster, speedOf);
        Ranking base = withReasons(SizeClassGuard.apply(scored, tier, scoring), q.reasons())
                .onlyAvailable(scoring.available(), bound);
        String explore = QualityBlend.exploreTarget(q.pool(), scoring, base.preferred());
        return explore == null ? base : exploring(base, explore, q.reasons());
    }

    /**
     * The candidates of the best tier among the available ones; empty when none is available. A
     * candidate no ready server has is never the tier: the guard would otherwise lead a call to its
     * size class, a model that cannot serve it.
     */
    private static List<Candidate> tierOf(List<Candidate> ranked, QualityBlend.Scoring scoring) {
        return bestTier(ranked.stream().filter(c -> scoring.available().test(c.model())).toList());
    }

    private static Ranking withReasons(Ranking r, Map<String, String> reasons) {
        return new Ranking(r.preferred(), r.alternatives(), reasons);
    }

    /** The explored model first, the ranking's own pick and alternatives behind it as the fallback. */
    private static Ranking exploring(Ranking byQuality, String explore, Map<String, String> reasons) {
        List<String> behind = new ArrayList<>(byQuality.acceptable());
        behind.remove(explore);
        Map<String, String> why = new java.util.HashMap<>(reasons);
        why.put(explore, QualityBlend.EXPLORE);
        return new Ranking(explore, behind, why);
    }

    /** The ranking over a scored pool: speed points raised on its scores, the best first, the rest within tolerance. */
    private static Ranking rankPool(List<Candidate> pool, String bound, long tolerance, long preferFaster,
                                    ToLongFunction<String> speedOf) {
        long fastest = pool.stream().mapToLong(c -> speedOf.applyAsLong(c.model())).max().orElse(0L);
        List<Candidate> raised = preferFaster <= 0 || fastest <= 0 ? pool : pool.stream()
                .map(c -> c.withScore(c.score() + speedPoints(speedOf.applyAsLong(c.model()), fastest, preferFaster)))
                .toList();
        Candidate best = bestOf(raised, bound);
        long floor = best.score() - Math.max(0L, tolerance);
        List<String> alternatives = raised.stream()
                .filter(c -> !c.model().equals(best.model()) && c.score() >= floor)
                .sorted(Comparator.comparingLong(Candidate::score).reversed())
                .map(Candidate::model)
                .distinct()
                .toList();
        return new Ranking(best.model(), alternatives);
    }

    /** The points a speed earns: {@code preferFaster} in proportion to {@code speed} over {@code fastest}. */
    static long speedPoints(long speed, long fastest, long preferFaster) {
        if (speed <= 0 || fastest <= 0) {
            return 0L;
        }
        return Math.round((double) preferFaster * speed / fastest);
    }

    /** The highest-scoring candidate; the bound model keeps a tie, then list order decides. */
    private static Candidate bestOf(List<Candidate> candidates, String bound) {
        Candidate best = candidates.stream().filter(c -> c.model().equals(bound)).findFirst().orElse(candidates.get(0));
        for (Candidate c : candidates) {
            if (c.score() > best.score()) {
                best = c;
            }
        }
        return best;
    }
}
