package ai.kubemoot.agent.modelserver;

import ai.kubemoot.agent.modelserver.ModelCandidates.Candidate;
import ai.kubemoot.agent.modelserver.ModelCandidates.Ranking;
import ai.kubemoot.agent.modelserver.QualityBlend.Evidence;

import java.util.ArrayList;
import java.util.Comparator;
import java.util.HashMap;
import java.util.List;
import java.util.Map;
import java.util.Optional;
import java.util.Set;

/**
 * Keeps speed from choosing between size classes on a guess.
 *
 * <p>The ranking holds the models within the quality margin of the best, and placement then
 * picks the one predicted to finish soonest. With no measured quality the margin is only the
 * size score, so a smaller model could win on speed over a larger one. This guard applies
 * these rules to a ranking before placement sees it:</p>
 * <ol>
 *   <li>Models of different size classes are never within the margin of each other, unless
 *       both have at least {@code minResults} measured results for the call's work. The larger
 *       class leads and the alternatives are of its class (a model of unknown size is
 *       compatible with any), so predicted completion only chooses among models of one class
 *       and among servers of one model.</li>
 *   <li>For {@link AgentWork#FACT_CHECK} and {@link AgentWork#ANSWER}, a model of a smaller
 *       class than the largest available capable one is never used, unless its measured
 *       quality for that work is at least as good, with at least {@code minResults} results
 *       on both sides.</li>
 *   <li>Where measured evidence holds two models close, the margin applies as before.</li>
 * </ol>
 */
final class SizeClassGuard {

    /** Kinds of work whose answers nobody reviews after them: speed never trades size class there. */
    static final Set<String> STRICT = Set.of(AgentWork.FACT_CHECK, AgentWork.ANSWER, AgentWork.LEGACY_REVIEW);

    private static final Map<String, Integer> RANK = Map.of("small", 0, "medium", 1, "large", 2);

    private SizeClassGuard() {}

    /**
     * The ranking with the rules applied. {@code tier} is the capable, available candidates of
     * the call; {@code scoring} is null when the call's work and evidence are unknown, so only
     * rule 1 applies, with no evidence.
     */
    static Ranking apply(Ranking r, List<Candidate> tier, QualityBlend.Scoring scoring) {
        Map<String, Candidate> byModel = new HashMap<>();
        tier.forEach(c -> byModel.putIfAbsent(c.model(), c));
        List<String> order = scoring != null && STRICT.contains(scoring.work())
                ? strictOrder(r, tier, scoring) : r.acceptable();
        if (order.isEmpty()) {
            return r;
        }
        String lead = lead(order, byModel, scoring);
        List<String> alternatives = order.stream()
                .filter(m -> !m.equals(lead) && compatible(lead, m, byModel, scoring))
                .toList();
        return new Ranking(lead, alternatives, r.reasons());
    }

    private static int rank(String model, Map<String, Candidate> byModel) {
        Candidate c = byModel.get(model);
        return c == null ? -1 : rankOf(c);
    }

    private static int rankOf(Candidate c) {
        return RANK.getOrDefault(c.size(), -1);
    }

    /** True when the two models may share a margin: the same or an unknown class, or both well measured. */
    private static boolean compatible(String a, String b, Map<String, Candidate> byModel, QualityBlend.Scoring s) {
        int ra = rank(a, byModel);
        int rb = rank(b, byModel);
        if (ra < 0 || rb < 0 || ra == rb) {
            return true;
        }
        return measured(a, s) && measured(b, s);
    }

    private static boolean measured(String model, QualityBlend.Scoring s) {
        return s != null && QualityBlend.evidenceOf(model, s).map(e -> e.count() >= s.minResults()).orElse(false);
    }

    /** The first of {@code order}, unless a larger class is there and the two are not both well measured. */
    private static String lead(List<String> order, Map<String, Candidate> byModel, QualityBlend.Scoring s) {
        String first = order.get(0);
        int top = order.stream().mapToInt(m -> rank(m, byModel)).max().orElse(-1);
        if (rank(first, byModel) >= top) {
            return first;
        }
        return order.stream()
                .filter(m -> rank(m, byModel) == top && !(measured(first, s) && measured(m, s)))
                .findFirst().orElse(first);
    }

    /**
     * For work nobody reviews: the acceptable models, minus those of a smaller class than the
     * largest available capable one without the measured right to be there, plus the largest
     * class's models when the ranking held none of them.
     */
    private static List<String> strictOrder(Ranking r, List<Candidate> tier, QualityBlend.Scoring s) {
        int top = tier.stream().mapToInt(SizeClassGuard::rankOf).max().orElse(-1);
        List<Candidate> largest = top < 0 ? List.of() : tier.stream().filter(c -> rankOf(c) == top).toList();
        List<String> order = new ArrayList<>();
        for (String m : r.acceptable()) {
            Optional<Candidate> c = tier.stream().filter(t -> t.model().equals(m)).findFirst();
            if (c.isEmpty() || top < 0 || rankOf(c.get()) == top || asGoodAsLargest(m, largest, s)) {
                order.add(m);
            }
        }
        largest.stream().sorted(Comparator.comparingLong(Candidate::score).reversed())
                .map(Candidate::model).filter(m -> !order.contains(m)).forEach(order::add);
        return order;
    }

    /** True when the model has enough results and is at least as right as every well-measured largest-class model. */
    private static boolean asGoodAsLargest(String model, List<Candidate> largest, QualityBlend.Scoring s) {
        Optional<Evidence> mine = QualityBlend.evidenceOf(model, s).filter(e -> e.count() >= s.minResults());
        if (mine.isEmpty()) {
            return false;
        }
        List<Evidence> theirs = largest.stream().map(c -> QualityBlend.evidenceOf(c.model(), s))
                .flatMap(Optional::stream).filter(e -> e.count() >= s.minResults()).toList();
        return !theirs.isEmpty() && theirs.stream().allMatch(e -> rate(mine.get()) >= rate(e));
    }

    private static double rate(Evidence e) {
        return (double) e.right() / e.count();
    }
}
