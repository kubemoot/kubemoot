package ai.kubemoot.agent.modelserver;

import com.fasterxml.jackson.databind.ObjectMapper;
import jakarta.enterprise.context.ApplicationScoped;
import jakarta.inject.Inject;
import java.util.concurrent.atomic.AtomicReference;
import org.eclipse.microprofile.config.inject.ConfigProperty;

import java.util.List;
import java.util.Optional;
import java.util.function.DoubleSupplier;
import java.util.function.Supplier;
import java.util.function.ToLongFunction;

/**
 * Which other models a mulling call may use instead of the agent's bound model.
 *
 * <p>Reads the operator-published candidate list
 * ({@code KUBEMOOT_MODEL_CANDIDATES_MULLING}) and the quality tolerance
 * ({@code KUBEMOOT_MODEL_CANDIDATE_TOLERANCE}, default
 * {@value #DEFAULT_TOLERANCE} score points). A candidate qualifies when its
 * quality score is at most the tolerance below the bound model's score. With the
 * {@code qualityBias} scoring over the model's size class, one size tier is
 * {@code |bias - 0.5| x 100} points apart at the extremes, so a strongly
 * quality-leaning (or speed-leaning) crew keeps its tier while a balanced crew
 * may use a warm neighbour tier.</p>
 *
 * <p>The triage phase has its own list ({@code KUBEMOOT_MODEL_CANDIDATES_TRIAGE}), and
 * each phase may carry a {@code preferFaster} weight
 * ({@code KUBEMOOT_MODEL_PREFER_FASTER_MULLING} and {@code _TRIAGE}) that favors the
 * candidate measured faster; see {@link ModelCandidates#rank}.</p>
 *
 * <p>With a {@link QualityContext}, the call's kind of work is scored by what fitness runs
 * measured about each available model build, blended with the size score (see
 * {@link QualityBlend}). {@code KUBEMOOT_MODEL_QUALITY_MIN_RESULTS} (default
 * {@value QualityBlend.Settings#DEFAULT_MIN_RESULTS}) is the results at which evidence
 * fully replaces size, and {@code KUBEMOOT_MODEL_QUALITY_EXPLORE_RATE} (default
 * {@value QualityBlend.Settings#DEFAULT_EXPLORE_RATE}) the chance that a gather or calculate
 * call tries a build with too little evidence. Both come from the crew's
 * CrewSchedulingPolicy {@code qualityEvidence}.</p>
 */
@ApplicationScoped
public class CandidatePolicy {

    /** Default tolerance in quality-score points. */
    public static final long DEFAULT_TOLERANCE = 10L;

    private final ObjectMapper mapper;
    private final Supplier<Rules> rulesSource;
    private final AtomicReference<Parsed> parsed = new AtomicReference<>();
    private final ModelQualityEvidence evidence;
    private final QualityBlend.Settings settings;
    private final DoubleSupplier random;

    /**
     * What a call needs to be scored by measured quality: its kind of work, the server
     * state that says which models and builds are available, and whether it may take
     * part in the exploration draw.
     */
    public record QualityContext(String work, List<ServerState> states, boolean mayExplore) {}

    /** One phase's ranking of a bound model and its candidates, scored for the call in {@code ctx}. */
    @FunctionalInterface
    public interface PhaseRanker {
        ModelCandidates.Ranking rank(String bound, ToLongFunction<String> speedOf, QualityContext ctx);
    }

    /** The rules as last read, with the candidate lists parsed. */
    private record Parsed(Rules rules, ModelCandidates mulling, ModelCandidates triage) {}

    /** The crew's candidate rules: the two phases' lists, the tolerance and each phase's preferFaster weight. */
    public record Rules(Optional<String> mullingJson, Optional<String> triageJson, long tolerance,
                        long preferFasterMulling, long preferFasterTriage) {}

    /** A policy that blends no measured quality. */
    public CandidatePolicy(ObjectMapper mapper, Optional<String> mullingJson, Optional<String> triageJson,
                           long tolerance, long preferFasterMulling, long preferFasterTriage) {
        this(mapper, null, new Rules(mullingJson, triageJson, tolerance, preferFasterMulling, preferFasterTriage),
                new QualityBlend.Settings(QualityBlend.Settings.DEFAULT_MIN_RESULTS, 0.0), () -> 1.0);
    }

    @Inject
    public CandidatePolicy(ObjectMapper mapper, ModelQualityEvidence evidence,
                           @ConfigProperty(name = "kubemoot.model.candidates-mulling") Optional<String> mullingJson,
                           @ConfigProperty(name = "kubemoot.model.candidates-triage") Optional<String> triageJson,
                           @ConfigProperty(name = "kubemoot.model.candidate-tolerance",
                                   defaultValue = "" + DEFAULT_TOLERANCE) long tolerance,
                           @ConfigProperty(name = "kubemoot.model.prefer-faster-mulling",
                                   defaultValue = "0") long preferFasterMulling,
                           @ConfigProperty(name = "kubemoot.model.prefer-faster-triage",
                                   defaultValue = "0") long preferFasterTriage,
                           @ConfigProperty(name = "kubemoot.model.quality-min-results",
                                   defaultValue = "" + QualityBlend.Settings.DEFAULT_MIN_RESULTS) long minResults,
                           @ConfigProperty(name = "kubemoot.model.quality-explore-rate",
                                   defaultValue = "" + QualityBlend.Settings.DEFAULT_EXPLORE_RATE) double exploreRate) {
        this(mapper, evidence, () -> published(new Rules(mullingJson, triageJson, tolerance,
                        preferFasterMulling, preferFasterTriage)),
                new QualityBlend.Settings(minResults, exploreRate), () -> java.util.concurrent.ThreadLocalRandom.current().nextDouble());
    }

    /** With the evidence store and settings given; {@code random} draws the exploration chance, in [0, 1). */
    public CandidatePolicy(ObjectMapper mapper, ModelQualityEvidence evidence, Rules rules,
                           QualityBlend.Settings settings, DoubleSupplier random) {
        this(mapper, evidence, () -> rules, settings, random);
    }

    /**
     * With the rules read when a call needs them: the operator rewrites the candidate lists while the
     * agent runs, as servers join and leave, and the lists parse again only when they change.
     */
    public CandidatePolicy(ObjectMapper mapper, ModelQualityEvidence evidence, Supplier<Rules> rulesSource,
                           QualityBlend.Settings settings, DoubleSupplier random) {
        this.mapper = mapper;
        this.rulesSource = rulesSource;
        this.evidence = evidence;
        this.settings = settings;
        this.random = random;
    }

    /** The configured rules, each one the operator published in the {@link ModelBinding} replacing its configured value. */
    static Rules published(Rules configured) {
        return new Rules(
                ModelBinding.publishedOr(ModelBinding.CANDIDATES_MULLING, configured.mullingJson()),
                ModelBinding.publishedOr(ModelBinding.CANDIDATES_TRIAGE, configured.triageJson()),
                configured.tolerance(),
                ModelBinding.weightOr(ModelBinding.PREFER_FASTER_MULLING, configured.preferFasterMulling()),
                ModelBinding.weightOr(ModelBinding.PREFER_FASTER_TRIAGE, configured.preferFasterTriage()));
    }

    private Parsed current() {
        Rules rules = rulesSource.get();
        Parsed seen = parsed.get();
        if (seen != null && seen.rules().equals(rules)) {
            return seen;
        }
        Parsed next = new Parsed(rules, ModelCandidates.parse(rules.mullingJson(), mapper),
                ModelCandidates.parse(rules.triageJson(), mapper));
        parsed.set(next);
        return next;
    }

    /**
     * The capabilities the crew's mulling rule requires that {@code model} lacks, as the operator
     * published them; empty when it lacks none or is not listed. The mulling phase is the agent's
     * work, the turn that uses tools and gives the finding.
     */
    public List<String> mullingUnmetOf(String model) {
        return current().mulling().unmetOf(model);
    }

    /** {@link #mullingUnmetOf(String)} for the triage rule; the two rules can differ. */
    public List<String> triageUnmetOf(String model) {
        return current().triage().unmetOf(model);
    }

    /**
     * The models a mulling call may use: the one to place first and its alternatives,
     * with the rule's preferFaster applied against {@code speedOf}.
     */
    public ModelCandidates.Ranking mullingRanking(String bound, ToLongFunction<String> speedOf) {
        Parsed p = current();
        return p.mulling().rank(bound, p.rules().tolerance(), p.rules().preferFasterMulling(), speedOf);
    }

    /** {@link #mullingRanking(String, ToLongFunction)} with the call's measured quality blended in. */
    public ModelCandidates.Ranking mullingRanking(String bound, ToLongFunction<String> speedOf, QualityContext ctx) {
        Parsed p = current();
        return p.mulling().rank(bound, p.rules().tolerance(), p.rules().preferFasterMulling(), speedOf, scoring(ctx));
    }

    /** The models a triage call may use, as {@link #mullingRanking} does for mulling. */
    public ModelCandidates.Ranking triageRanking(String bound, ToLongFunction<String> speedOf) {
        Parsed p = current();
        return p.triage().rank(bound, p.rules().tolerance(), p.rules().preferFasterTriage(), speedOf);
    }

    /** {@link #triageRanking(String, ToLongFunction)} with the call's measured quality blended in. */
    public ModelCandidates.Ranking triageRanking(String bound, ToLongFunction<String> speedOf, QualityContext ctx) {
        Parsed p = current();
        return p.triage().rank(bound, p.rules().tolerance(), p.rules().preferFasterTriage(), speedOf, scoring(ctx));
    }

    /**
     * What scoring this call needs; null when there is no evidence store or no context, so
     * size decides. The exploration draw is taken only for a call that may explore and does
     * a kind of work a peer reviews, so other calls never consume it.
     */
    private QualityBlend.Scoring scoring(QualityContext ctx) {
        if (evidence == null || ctx == null) {
            return null;
        }
        boolean explore = ctx.mayExplore() && QualityBlend.EXPLORABLE.contains(ctx.work())
                && random.getAsDouble() < settings.exploreRate();
        return new QualityBlend.Scoring(ctx.work(), model -> hosted(ctx.states(), model),
                model -> buildOf(ctx.states(), model), evidence::of, settings.minResults(), explore);
    }

    /** Whether a ready server hosts the model: the only candidates are what is available now. */
    static boolean hosted(List<ServerState> states, String model) {
        return states.stream().anyMatch(st -> st.ready() && st.hasModel(model));
    }

    /** The build the first ready server hosting the model published for it. */
    static Optional<String> buildOf(List<ServerState> states, String model) {
        return states.stream()
                .filter(st -> st.ready() && st.hasModel(model))
                .map(st -> st.buildOf(model))
                .flatMap(Optional::stream)
                .map(ModelBuild::id)
                .filter(id -> !id.isEmpty())
                .findFirst();
    }
}
