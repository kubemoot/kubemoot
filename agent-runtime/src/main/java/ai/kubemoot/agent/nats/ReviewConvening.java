package ai.kubemoot.agent.nats;

import com.fasterxml.jackson.databind.JsonNode;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

import java.util.ArrayList;
import java.util.Collection;
import java.util.Comparator;
import java.util.LinkedHashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Optional;
import java.util.Set;
import java.util.TreeSet;
import java.util.regex.Pattern;

/**
 * Which analysts the coordinator convenes for the review phase, as the crew's consensus
 * archetype declares. In {@code domain} mode an analyst reviews when its declared domains
 * touch the question's domains (named by the coordinator's own selection call) or the
 * domains of the agents that gathered the data. When no analyst matches, the fallback
 * names who reviews, so a crew that has analysts never reviews with none. In {@code all}
 * mode the coordinator's own analyst selection stands, or every analyst when it made none.
 *
 * <p>An agent's domains are the {@code domains} of its resume. An analyst that declares none is a
 * generalist (a cross-cutting reviewer such as arithmetic over any data) and reviews every
 * discussion in domain mode, unless the archetype sets {@link Generalists#SELECTED}: it then reviews
 * only when the coordinator selected it for the question. A generalist that declares {@code work: calculate}
 * is a calculator, not a fact-checker of every answer: it reviews when the coordinator selected it or when
 * the findings contain a calculation ({@link #hasCalculation}). When no analyst's domain is touched, no
 * generalist is convened and the crew's fallback is not set to {@code all}, the plan is {@link #BASIS_NONE}: nobody is
 * relevant, and the coordinator may finish without a review when every finding agrees.
 * Terms are compared as lower-case alphanumeric tokens.
 * Parsed with readTree only, never records or readValue (GraalVM native).
 */
final class ReviewConvening {

    /** Which analysts review. */
    enum Convene { ALL, DOMAIN }

    /** Who reviews when {@link Convene#DOMAIN} matches no analyst. */
    enum Fallback { PRIMARY, ALL }

    /**
     * Whether an analyst that declares no domain reviews every discussion ({@code ALWAYS}) or only the
     * discussions where the coordinator selected it ({@code SELECTED}).
     */
    enum Generalists { ALWAYS, SELECTED }

    /**
     * Whether the convened analysts review at once ({@code TOGETHER}) or the generalists review first and
     * the analysts that declare a domain after every generalist has replied ({@code GENERALISTS_FIRST}).
     */
    enum Order { TOGETHER, GENERALISTS_FIRST }

    /**
     * When the review phase runs: after every evaluation ({@code ALWAYS}, today's behavior), only when the
     * evaluation produced a concern, a block, a failure or differing verdicts ({@code DISAGREEMENT}), or
     * never ({@code NEVER}).
     */
    enum When { ALWAYS, DISAGREEMENT, NEVER }

    /** The archetype's review declaration. */
    record Policy(Convene convene, Fallback fallback, Generalists generalists, Order order, When when) {
        static final Policy LEGACY = new Policy(Convene.ALL, Fallback.PRIMARY);

        Policy(Convene convene, Fallback fallback) {
            this(convene, fallback, Generalists.ALWAYS);
        }

        Policy(Convene convene, Fallback fallback, Generalists generalists) {
            this(convene, fallback, generalists, Order.TOGETHER);
        }

        Policy(Convene convene, Fallback fallback, Generalists generalists, Order order) {
            this(convene, fallback, generalists, order, When.ALWAYS);
        }
    }

    /**
     * The passes of a review: the analysts convened first, and the ones convened once every one of
     * those has replied. {@code second} is empty when the review is one pass.
     */
    record Passes(List<String> first, List<String> second) {}

    /**
     * The analysts to convene. {@code circle} is empty when every analyst is convened (review_ready
     * then carries no inner circle); {@code basis} says why, for the log and the bus message.
     */
    record Plan(List<String> circle, String basis) {}

    static final String BASIS_ALL = "all";
    static final String BASIS_SELECTED = "selected";
    static final String BASIS_DOMAIN = "domain";
    static final String BASIS_PRIMARY = "primary";
    static final String BASIS_FALLBACK_ALL = "fallback-all";
    /** No analyst is relevant to the answer: no review is convened. */
    static final String BASIS_NONE = "none";
    static final String BASIS_GENERALISTS = "generalists";

    private static final String FIELD_NAME = "name";
    private static final String FIELD_WORK = "work";
    private static final String FIELD_TOOLS = "tools";
    private static final String WORK_CALCULATE = "calculate";
    private static final Pattern CALL_TOOL = Pattern.compile("\\[CALL [^\\]]*?\\btool=([^\\]\\s]+)");
    private static final String FIELD_DOMAINS = "domains";
    private static final String TOKEN_SEPARATOR = "[^a-z0-9]+";
    private static final int MIN_TOKEN_CHARS = 2;

    private static final Logger log = LoggerFactory.getLogger(ReviewConvening.class);

    private ReviewConvening() {}

    /** The policy from the two environment values; a missing or unknown value keeps today's behavior. */
    static Policy policy(Optional<String> convene, Optional<String> fallback) {
        return policy(convene, fallback, Optional.empty());
    }

    /** The policy from the three environment values; a missing or unknown value keeps today's behavior. */
    static Policy policy(Optional<String> convene, Optional<String> fallback, Optional<String> generalists) {
        return policy(convene, fallback, generalists, Optional.empty());
    }

    /** The policy from the four environment values; a missing or unknown value keeps today's behavior. */
    static Policy policy(Optional<String> convene, Optional<String> fallback, Optional<String> generalists,
                         Optional<String> order) {
        return policy(convene, fallback, generalists, order, Optional.empty());
    }

    /**
     * The policy from the five environment values. A missing value keeps today's behavior; an unknown one
     * keeps it too, with a warning, for every setting alike (see {@link #parse}).
     */
    static Policy policy(Optional<String> convene, Optional<String> fallback, Optional<String> generalists,
                         Optional<String> order, Optional<String> when) {
        return new Policy(parse(Convene.class, convene, Convene.ALL, "convene"),
                parse(Fallback.class, fallback, Fallback.PRIMARY, "fallback"),
                parse(Generalists.class, generalists, Generalists.ALWAYS, BASIS_GENERALISTS),
                parse(Order.class, order, Order.TOGETHER, "order"),
                parse(When.class, when, When.ALWAYS, "when"));
    }

    /** The reviewWhen value; absent is {@link When#ALWAYS}, and so is an unknown value, with a warning. */
    static When when(Optional<String> value) {
        return parse(When.class, value, When.ALWAYS, "when");
    }

    /**
     * The constant of {@code type} the setting names, ignoring case, spaces around it and underscores
     * (generalistsFirst is GENERALISTS_FIRST); {@code fallback} when it is absent, and with a warning when
     * it is present and unknown.
     */
    private static <E extends Enum<E>> E parse(Class<E> type, Optional<String> value, E fallback, String setting) {
        var text = value.orElse("").strip();
        if (text.isEmpty()) return fallback;
        for (E e : type.getEnumConstants()) {
            if (e.name().replace("_", "").equalsIgnoreCase(text)) return e;
        }
        log.warn("Unknown review {} '{}' (expected one of {}); using {}", setting, text,
                List.of(type.getEnumConstants()), fallback);
        return fallback;
    }

    /**
     * Splits the convened {@code reviewers} into the passes the policy's order asks for. With
     * {@link Order#GENERALISTS_FIRST} the reviewers that declare no domain come first and the others
     * second; when either group is empty, or the order is {@link Order#TOGETHER}, it is one pass.
     */
    static Passes passes(Policy policy, Collection<String> reviewers, JsonNode resumes) {
        var all = List.copyOf(reviewers);
        if (policy.order() != Order.GENERALISTS_FIRST) return new Passes(all, List.of());
        var terms = termsByAgent(resumes);
        var generalists = new ArrayList<String>();
        var domain = new ArrayList<String>();
        for (String name : all) {
            (terms.getOrDefault(name, Set.of()).isEmpty() ? generalists : domain).add(name);
        }
        if (generalists.isEmpty() || domain.isEmpty()) return new Passes(all, List.of());
        return new Passes(List.copyOf(generalists), List.copyOf(domain));
    }

    /**
     * What the findings so far say about the review: whether they hold a calculation to check
     * ({@link #hasCalculation}) and whether any agent dissented (a concern, a block or a failure).
     */
    record Findings(boolean calculation, boolean dissent) {
        static final Findings QUIET = new Findings(false, false);
    }

    /** {@link #plan} for findings that hold no calculation and no dissent. */
    static Plan plan(Policy policy, JsonNode resumes, Collection<String> questionDomains,
                     Collection<String> gatherers, Collection<String> selected, String userQuery) {
        return plan(policy, resumes, questionDomains, gatherers, selected, userQuery, Findings.QUIET);
    }

    /**
     * Plans the review. In domain mode an analyst that declares no domains reviews every discussion,
     * except a calculating one, which reviews when selected or when {@code calculation} says the findings
     * hold a calculation to check.
     *
     * @param resumes         the crew resumes array (agents and skills)
     * @param questionDomains the domains the coordinator named for the question
     * @param gatherers       the agents that gathered data in this discussion
     * @param selected        the analysts the coordinator itself selected, possibly none
     * @param userQuery       the question, used only to rank a fallback
     * @param findings        what the findings say: a calculation to check, or a dissent, which never lets
     *                        the plan be {@link #BASIS_NONE} (every analyst reviews instead)
     */
    static Plan plan(Policy policy, JsonNode resumes, Collection<String> questionDomains,
                     Collection<String> gatherers, Collection<String> selected, String userQuery,
                     Findings findings) {
        var analysts = CrewAnalysts.analysts(resumes);
        if (analysts.isEmpty()) return new Plan(List.of(), BASIS_ALL);
        var chosen = new ArrayList<String>(selected);
        if (policy.convene() == Convene.ALL) {
            return chosen.isEmpty() ? new Plan(List.of(), BASIS_ALL) : new Plan(chosen, BASIS_SELECTED);
        }
        var terms = termsByAgent(resumes);
        var context = context(questionDomains, gatherers, terms);
        var base = new LinkedHashSet<>(chosen);
        base.addAll(namesWithOverlap(analysts, terms, context));
        var always = policy.generalists() == Generalists.ALWAYS ? generalists(analysts, terms, findings.calculation())
                : List.<String>of();
        if (!base.isEmpty()) return withGeneralists(base, always, BASIS_DOMAIN);
        var fallback = fallback(policy.fallback(), analysts, terms, context, userQuery);
        if (!fallback.circle().isEmpty()) return withGeneralists(new LinkedHashSet<>(fallback.circle()), always, fallback.basis());
        return policy.fallback() == Fallback.PRIMARY ? unmatched(always, analysts.size(), findings.dissent(), declaresDomains(analysts, terms)) : fallback;
    }

    /** True when at least one analyst declares a domain, so relevance to an answer can be judged. */
    private static boolean declaresDomains(List<JsonNode> analysts, Map<String, Set<String>> terms) {
        return analysts.stream().anyMatch(a -> !terms.getOrDefault(a.path(FIELD_NAME).asText(), Set.of()).isEmpty());
    }

    private static Plan withGeneralists(Set<String> base, List<String> generalists, String basis) {
        var names = new LinkedHashSet<>(base);
        names.addAll(generalists);
        return new Plan(List.copyOf(names), basis);
    }

    /**
     * The plan for an answer that touches no analyst's domain: the generalists that review anyway, every analyst
     * when they all are generalists, when no analyst declares a domain (relevance cannot be judged) or when an agent
     * dissented, else nobody.
     */
    private static Plan unmatched(List<String> generalists, int analystCount, boolean dissent,
                                  boolean relevanceKnown) {
        if (!relevanceKnown || generalists.size() == analystCount || (generalists.isEmpty() && dissent)) {
            return new Plan(List.of(), BASIS_FALLBACK_ALL);
        }
        if (generalists.isEmpty()) return new Plan(List.of(), BASIS_NONE);
        return new Plan(generalists, BASIS_GENERALISTS);
    }

    /**
     * Whether the findings contain a calculation to check: an agent that declares {@code work: calculate}
     * gathered one of them, or a finding's {@code [CALL ...]} line names a tool that only calculating agents
     * hold (a tool in no other agent's resume, so it is declared, not named here).
     */
    static boolean hasCalculation(JsonNode resumes, Collection<String> gatherers, Collection<String> findings) {
        var calculators = new TreeSet<String>();
        var calculatorTools = new TreeSet<String>();
        var otherTools = new TreeSet<String>();
        sortTools(resumes, calculators, calculatorTools, otherTools);
        if (calculators.isEmpty()) return false;
        if (gatherers != null && gatherers.stream().anyMatch(calculators::contains)) return true;
        calculatorTools.removeAll(otherTools);
        for (String finding : findings) {
            var matcher = CALL_TOOL.matcher(finding == null ? "" : finding);
            while (matcher.find()) {
                if (calculatorTools.contains(matcher.group(1))) return true;
            }
        }
        return false;
    }

    private static void sortTools(JsonNode resumes, Set<String> calculators, Set<String> calculatorTools,
                                  Set<String> otherTools) {
        if (resumes == null || !resumes.isArray()) return;
        for (var node : resumes) {
            boolean calculates = isCalculator(node);
            if (calculates) calculators.add(node.path(FIELD_NAME).asText(""));
            var tools = node.path(FIELD_TOOLS);
            if (!tools.isArray()) continue;
            tools.forEach(t -> (calculates ? calculatorTools : otherTools).add(t.asText("")));
        }
    }

    private static boolean isCalculator(JsonNode resume) {
        return WORK_CALCULATE.equalsIgnoreCase(resume.path(FIELD_WORK).asText("").strip());
    }

    /**
     * The analysts that declare no domain: they review every discussion in domain mode. A calculating
     * generalist is left out unless the findings hold a calculation.
     */
    private static List<String> generalists(List<JsonNode> analysts, Map<String, Set<String>> terms,
                                            boolean calculation) {
        var names = new ArrayList<String>();
        for (var node : analysts) {
            String name = node.path(FIELD_NAME).asText();
            boolean declaresDomain = !terms.getOrDefault(name, Set.of()).isEmpty();
            boolean leftOut = isCalculator(node) && !calculation;
            if (!declaresDomain && !leftOut) names.add(name);
        }
        return names;
    }

    private static Plan fallback(Fallback fallback, List<JsonNode> analysts, Map<String, Set<String>> terms,
                                 Set<String> context, String userQuery) {
        if (fallback == Fallback.ALL) return new Plan(List.of(), BASIS_FALLBACK_ALL);
        var withQuery = new TreeSet<>(context);
        withQuery.addAll(tokens(userQuery));
        String best = bestMatch(analysts, terms, withQuery);
        return best == null ? new Plan(List.of(), BASIS_FALLBACK_ALL) : new Plan(List.of(best), BASIS_PRIMARY);
    }

    /** The analyst sharing the most terms with {@code context}, the first by name on a tie; null when none shares any. */
    private static String bestMatch(List<JsonNode> analysts, Map<String, Set<String>> terms, Set<String> context) {
        String best = null;
        int bestScore = 0;
        for (var node : analysts.stream().sorted(Comparator.comparing(n -> n.path(FIELD_NAME).asText())).toList()) {
            String name = node.path(FIELD_NAME).asText();
            int score = overlap(terms.getOrDefault(name, Set.of()), context);
            if (score > bestScore) {
                best = name;
                bestScore = score;
            }
        }
        return best;
    }

    private static List<String> namesWithOverlap(List<JsonNode> analysts, Map<String, Set<String>> terms,
                                                 Set<String> context) {
        var names = new ArrayList<String>();
        for (var node : analysts) {
            String name = node.path(FIELD_NAME).asText();
            if (overlap(terms.getOrDefault(name, Set.of()), context) > 0) names.add(name);
        }
        return names;
    }

    private static int overlap(Set<String> agentTerms, Set<String> context) {
        int shared = 0;
        for (String term : agentTerms) {
            if (context.contains(term)) shared++;
        }
        return shared;
    }

    /**
     * The agents that gathered data in a discussion: those that agreed or raised a concern, and the
     * selected agents that are not analysts.
     */
    static Set<String> gatherers(Collection<String> agreed, Collection<String> concerned,
                                 Collection<String> selected, Set<String> analysts) {
        var names = new LinkedHashSet<String>(agreed);
        names.addAll(concerned);
        if (selected != null) {
            selected.stream().filter(name -> !analysts.contains(name)).forEach(names::add);
        }
        return names;
    }

    /** The question's domains plus the declared terms of every agent that gathered data. */
    private static Set<String> context(Collection<String> questionDomains, Collection<String> gatherers,
                                       Map<String, Set<String>> terms) {
        var context = new TreeSet<String>();
        if (questionDomains != null) questionDomains.forEach(d -> context.addAll(tokens(d)));
        if (gatherers != null) {
            gatherers.forEach(g -> context.addAll(terms.getOrDefault(g, Set.of())));
        }
        return context;
    }

    /** Each agent's terms: its declared domains. */
    static Map<String, Set<String>> termsByAgent(JsonNode resumes) {
        var byAgent = new LinkedHashMap<String, Set<String>>();
        if (resumes == null || !resumes.isArray()) return byAgent;
        for (var node : resumes) {
            String name = node.path(FIELD_NAME).asText("");
            if (name.isEmpty()) continue;
            byAgent.put(name, tokensOf(node.path(FIELD_DOMAINS)));
        }
        return byAgent;
    }

    private static Set<String> tokensOf(JsonNode array) {
        var out = new TreeSet<String>();
        if (array != null && array.isArray()) array.forEach(n -> out.addAll(tokens(n.asText(""))));
        return out;
    }

    /** Lower-case alphanumeric tokens of {@code text}, dropping one-character fragments. */
    static Set<String> tokens(String text) {
        var out = new TreeSet<String>();
        if (text == null) return out;
        for (String token : text.toLowerCase(Locale.ROOT).split(TOKEN_SEPARATOR)) {
            if (token.length() >= MIN_TOKEN_CHARS) out.add(token);
        }
        return out;
    }
}
