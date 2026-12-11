package ai.kubemoot.agent.nats;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import org.junit.jupiter.api.Test;

import java.util.List;
import java.util.Optional;
import java.util.Set;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;

class ReviewConveningTest {

    private static final ObjectMapper MAPPER = new ObjectMapper();
    private static final String PROXMOX_PVE = "proxmox-pve";
    private static final String PROXMOX_ADVISOR = "proxmox-advisor";
    private static final String GPU_ADVISOR = "nvidia-gpu-advisor";
    private static final String K8S_ADVISOR = "k8s-advisor";
    private static final String K8S_NODES = "k8s-nodes";

    private static final ReviewConvening.Policy DOMAIN_PRIMARY =
            new ReviewConvening.Policy(ReviewConvening.Convene.DOMAIN, ReviewConvening.Fallback.PRIMARY);
    private static final ReviewConvening.Policy DOMAIN_ALL =
            new ReviewConvening.Policy(ReviewConvening.Convene.DOMAIN, ReviewConvening.Fallback.ALL);

    private static final String CREW = """
            [{"name":"proxmox-pve","role":"tooler","domains":["proxmox","hypervisor"]},
             {"name":"k8s-nodes","role":"tooler","domains":["kubernetes"]},
             {"name":"internet-search","role":"tooler","keywords":["proxmox","gpu","kubernetes"]},
             {"name":"proxmox-advisor","role":"analyst","domains":["proxmox","virtualization"]},
             {"name":"nvidia-gpu-advisor","role":"analyst","domains":["gpu","cuda"]},
             {"name":"k8s-advisor","role":"analyst","domains":["kubernetes"]},
             {"name":"obs-advisor","role":"analyst","domains":["prometheus","metrics"]},
             {"name":"a-skill","kind":"skill","description":"x"}]
            """;

    private static JsonNode crew() throws Exception {
        return MAPPER.readTree(CREW);
    }

    private static ReviewConvening.Plan plan(ReviewConvening.Policy policy, List<String> domains,
                                             List<String> gatherers, List<String> selected, String query)
            throws Exception {
        return ReviewConvening.plan(policy, crew(), domains, gatherers, selected, query);
    }

    @Test
    void domainMode_aProxmoxAnswerIsReviewedByTheProxmoxAnalystOnly() throws Exception {
        var plan = plan(DOMAIN_PRIMARY, List.of("Proxmox VE"), List.of(PROXMOX_PVE), List.of(), "Describe the proxmox nodes.");

        assertEquals(List.of(PROXMOX_ADVISOR), plan.circle());
        assertEquals(ReviewConvening.BASIS_DOMAIN, plan.basis());
    }

    @Test
    void domainMode_theGatheringToolersDomainsCountEvenWhenTheQuestionNamesNone() throws Exception {
        var plan = plan(DOMAIN_PRIMARY, List.of(), List.of(K8S_NODES), List.of(), "How many namespaces?");

        assertEquals(List.of(K8S_ADVISOR), plan.circle());
    }

    @Test
    void domainMode_aQuestionThatSpansDomainsConvenesEachAnalystItTouches() throws Exception {
        var plan = plan(DOMAIN_PRIMARY, List.of("kubernetes", "GPU"), List.of(K8S_NODES), List.of(), "q");

        assertEquals(Set.of(K8S_ADVISOR, GPU_ADVISOR), Set.copyOf(plan.circle()));
    }

    @Test
    void domainMode_keywordsNeverMatch_onlyDeclaredDomainsDo() throws Exception {
        // internet-search has broad keywords and no domains.
        var plan = plan(DOMAIN_PRIMARY, List.of("Prometheus"), List.of("internet-search"), List.of(), "q");

        assertEquals(List.of("obs-advisor"), plan.circle(), "keywords never widen the match");
    }

    private static final String MIXED_CREW = """
            [{"name":"proxmox-pve","role":"tooler","domains":["proxmox"]},
             {"name":"proxmox-advisor","role":"analyst","domains":["proxmox"]},
             {"name":"k8s-advisor","role":"analyst","domains":["kubernetes"]},
             {"name":"compute","role":"analyst","keywords":["count","sum"]}]
            """;

    @Test
    void mixedCrew_anAnalystWithoutDomainsReviewsEveryDiscussionAsAGeneralist() throws Exception {
        var plan = ReviewConvening.plan(DOMAIN_PRIMARY, MAPPER.readTree(MIXED_CREW), List.of("proxmox"),
                List.of(PROXMOX_PVE), List.of(), "Describe the proxmox nodes.");

        assertEquals(Set.of(PROXMOX_ADVISOR, "compute"), Set.copyOf(plan.circle()));
        assertEquals(ReviewConvening.BASIS_DOMAIN, plan.basis());
    }

    @Test
    void mixedCrew_aQuestionNoDomainTouchesGetsTheBestRankedAnalystAndTheGeneralist() throws Exception {
        var plan = ReviewConvening.plan(DOMAIN_PRIMARY, MAPPER.readTree(MIXED_CREW), List.of(), List.of(),
                List.of(), "Is kubernetes healthy?");

        assertEquals(Set.of(K8S_ADVISOR, "compute"), Set.copyOf(plan.circle()));
        assertEquals(ReviewConvening.BASIS_PRIMARY, plan.basis());
    }

    @Test
    void mixedCrew_withNothingToRankByOnlyTheGeneralistReviews() throws Exception {
        var plan = ReviewConvening.plan(DOMAIN_PRIMARY, MAPPER.readTree(MIXED_CREW), List.of(), List.of(),
                List.of(), "Hello");

        assertEquals(List.of("compute"), plan.circle(), "an unrelated domain advisor has nothing to check");
        assertEquals(ReviewConvening.BASIS_GENERALISTS, plan.basis());
    }

    @Test
    void aCrewOfGeneralistsOnlyHasEveryAnalystReview() throws Exception {
        var crew = MAPPER.readTree("[{\"name\":\"a\",\"role\":\"analyst\"},{\"name\":\"b\",\"role\":\"analyst\"}]");

        var plan = ReviewConvening.plan(DOMAIN_PRIMARY, crew, List.of("x"), List.of(), List.of(), "q");

        assertTrue(plan.circle().isEmpty());
    }

    @Test
    void gatherers_areTheAgentsThatAgreedOrObjectedAndTheSelectedToolers() {
        var names = ReviewConvening.gatherers(List.of("a"), List.of("b"), Set.of("c", PROXMOX_ADVISOR),
                Set.of(PROXMOX_ADVISOR));

        assertEquals(Set.of("a", "b", "c"), names);
        assertEquals(Set.of("a"), ReviewConvening.gatherers(List.of("a"), List.of(), null, Set.of()));
    }

    @Test
    void domainMode_theCoordinatorsOwnAnalystSelectionIsKeptAlongsideTheMatches() throws Exception {
        var plan = plan(DOMAIN_PRIMARY, List.of("proxmox"), List.of(PROXMOX_PVE), List.of(GPU_ADVISOR), "q");

        assertEquals(Set.of(GPU_ADVISOR, PROXMOX_ADVISOR), Set.copyOf(plan.circle()));
    }

    @Test
    void noMatch_primaryFallbackConvenesTheBestRankedAnalystFromTheQuestionWords() throws Exception {
        var plan = plan(DOMAIN_PRIMARY, List.of("unknown"), List.of("internet-search"), List.of(),
                "Is CUDA installed on the host?");

        assertEquals(List.of(GPU_ADVISOR), plan.circle());
        assertEquals(ReviewConvening.BASIS_PRIMARY, plan.basis());
    }

    @Test
    void noMatch_primaryFallbackWithNothingToRankByAndNoGeneralistConvenesNobody() throws Exception {
        var plan = plan(DOMAIN_PRIMARY, List.of(), List.of(), List.of(), "Hello there");

        assertTrue(plan.circle().isEmpty());
        assertEquals(ReviewConvening.BASIS_NONE, plan.basis(), "nobody is relevant: the answer may finish without review");
    }

    @Test
    void allFallback_aGathererThatCarriesDataConvenesItsDomainNotEveryAnalyst() throws Exception {
        var withData = plan(DOMAIN_ALL, List.of(), List.of(K8S_NODES), List.of(), "q");
        var noFinding = plan(DOMAIN_ALL, List.of(), List.of(), List.of(), "q");

        assertEquals(ReviewConvening.BASIS_DOMAIN, withData.basis());
        assertEquals(List.of(K8S_ADVISOR), withData.circle());
        assertEquals(ReviewConvening.BASIS_FALLBACK_ALL, noFinding.basis(), "a failed gatherer posts no finding");
    }

    @Test
    void noMatch_allFallbackConvenesEveryAnalyst() throws Exception {
        var plan = plan(DOMAIN_ALL, List.of("unknown"), List.of(), List.of(), "cuda?");

        assertTrue(plan.circle().isEmpty());
        assertEquals(ReviewConvening.BASIS_FALLBACK_ALL, plan.basis());
    }

    @Test
    void allMode_keepsTodaysBehavior() throws Exception {
        var none = plan(ReviewConvening.Policy.LEGACY, List.of("proxmox"), List.of(PROXMOX_PVE), List.of(), "q");
        assertTrue(none.circle().isEmpty());
        assertEquals(ReviewConvening.BASIS_ALL, none.basis());

        var picked = plan(ReviewConvening.Policy.LEGACY, List.of("proxmox"), List.of(PROXMOX_PVE), List.of(K8S_ADVISOR), "q");
        assertEquals(List.of(K8S_ADVISOR), picked.circle());
        assertEquals(ReviewConvening.BASIS_SELECTED, picked.basis());
    }

    @Test
    void aCrewWithoutAnalystsHasNoCircleInAnyMode() throws Exception {
        var toolersOnly = MAPPER.readTree("[{\"name\":\"k8s-nodes\",\"role\":\"tooler\",\"domains\":[\"kubernetes\"]}]");

        var plan = ReviewConvening.plan(DOMAIN_PRIMARY, toolersOnly, List.of("kubernetes"), List.of(K8S_NODES), List.of(), "q");

        assertTrue(plan.circle().isEmpty());
    }

    @Test
    void missingOrMalformedResumesGiveNoCircle() throws Exception {
        assertTrue(ReviewConvening.plan(DOMAIN_PRIMARY, null, List.of("x"), List.of(), List.of(), "q").circle().isEmpty());
        assertTrue(ReviewConvening.plan(DOMAIN_PRIMARY, MAPPER.readTree("{}"), List.of("x"), List.of(), List.of(), "q")
                .circle().isEmpty());
    }

    @Test
    void policyReadsTheTwoSettingsAndAnythingElseKeepsTodaysBehavior() {
        assertEquals(DOMAIN_ALL, ReviewConvening.policy(Optional.of(" Domain "), Optional.of("ALL")));
        assertEquals(DOMAIN_PRIMARY, ReviewConvening.policy(Optional.of("domain"), Optional.of("primary")));
        assertEquals(ReviewConvening.Policy.LEGACY, ReviewConvening.policy(Optional.empty(), Optional.empty()));
        assertEquals(ReviewConvening.Policy.LEGACY, ReviewConvening.policy(Optional.of("bogus"), Optional.of("bogus")));
    }

    private static final ReviewConvening.Policy DOMAIN_SELECTED = new ReviewConvening.Policy(
            ReviewConvening.Convene.DOMAIN, ReviewConvening.Fallback.PRIMARY, ReviewConvening.Generalists.SELECTED);

    @Test
    void generalistsSelected_aGeneralistTheCoordinatorDidNotSelectDoesNotReview() throws Exception {
        var plan = ReviewConvening.plan(DOMAIN_SELECTED, MAPPER.readTree(MIXED_CREW), List.of("proxmox"),
                List.of(PROXMOX_PVE), List.of(), "Describe the proxmox nodes.");

        assertEquals(List.of(PROXMOX_ADVISOR), plan.circle());
        assertEquals(ReviewConvening.BASIS_DOMAIN, plan.basis());
    }

    @Test
    void generalistsSelected_aGeneralistTheCoordinatorSelectedStillReviews() throws Exception {
        var plan = ReviewConvening.plan(DOMAIN_SELECTED, MAPPER.readTree(MIXED_CREW), List.of("proxmox"),
                List.of(PROXMOX_PVE), List.of("compute"), "Which node has the most memory?");

        assertEquals(Set.of(PROXMOX_ADVISOR, "compute"), Set.copyOf(plan.circle()));
    }

    @Test
    void generalistsSelected_aCrewOfGeneralistsOnlyKeepsEveryAnalystReviewingWhenNoneWasSelected() throws Exception {
        var crew = MAPPER.readTree("[{\"name\":\"a\",\"role\":\"analyst\"},{\"name\":\"b\",\"role\":\"analyst\"}]");

        var plan = ReviewConvening.plan(DOMAIN_SELECTED, crew, List.of("x"), List.of(), List.of(), "q");

        assertTrue(plan.circle().isEmpty());
        assertEquals(ReviewConvening.BASIS_FALLBACK_ALL, plan.basis(), "no analyst declares a domain: relevance cannot be judged");
    }

    @Test
    void generalistsSelected_aQuestionNoDomainTouchesStillGetsTheBestRankedAnalyst() throws Exception {
        var plan = ReviewConvening.plan(DOMAIN_SELECTED, MAPPER.readTree(MIXED_CREW), List.of(), List.of(),
                List.of(), "Is kubernetes healthy?");

        assertEquals(List.of(K8S_ADVISOR), plan.circle());
        assertEquals(ReviewConvening.BASIS_PRIMARY, plan.basis());
    }

    @Test
    void policyReadsTheGeneralistsSettingAndAnythingElseKeepsGeneralistsReviewing() {
        assertEquals(ReviewConvening.Generalists.SELECTED, ReviewConvening.policy(
                Optional.of("domain"), Optional.of("primary"), Optional.of(" Selected ")).generalists());
        assertEquals(ReviewConvening.Generalists.ALWAYS, ReviewConvening.policy(
                Optional.of("domain"), Optional.of("primary"), Optional.of("always")).generalists());
        assertEquals(ReviewConvening.Generalists.ALWAYS, ReviewConvening.policy(
                Optional.of("domain"), Optional.of("primary"), Optional.of("bogus")).generalists());
        assertEquals(ReviewConvening.Generalists.ALWAYS, ReviewConvening.policy(
                Optional.empty(), Optional.empty(), Optional.empty()).generalists());
    }

    private static final ReviewConvening.Policy GENERALISTS_FIRST = new ReviewConvening.Policy(
            ReviewConvening.Convene.DOMAIN, ReviewConvening.Fallback.PRIMARY, ReviewConvening.Generalists.ALWAYS,
            ReviewConvening.Order.GENERALISTS_FIRST);
    private static final String ORDER_CREW = """
            [{"name":"compute","role":"analyst"},
             {"name":"k8s-advisor","role":"analyst","domains":["kubernetes"]},
             {"name":"proxmox-advisor","role":"analyst","domains":["proxmox"]}]
            """;

    @Test
    void passes_generalistsFirstSplitsTheReviewersByDeclaredDomain() throws Exception {
        var passes = ReviewConvening.passes(GENERALISTS_FIRST,
                List.of(K8S_ADVISOR, "compute", PROXMOX_ADVISOR), MAPPER.readTree(ORDER_CREW));

        assertEquals(List.of("compute"), passes.first());
        assertEquals(List.of(K8S_ADVISOR, PROXMOX_ADVISOR), passes.second());
    }

    @Test
    void passes_togetherIsOnePass() throws Exception {
        var passes = ReviewConvening.passes(DOMAIN_PRIMARY,
                List.of(K8S_ADVISOR, "compute"), MAPPER.readTree(ORDER_CREW));

        assertEquals(List.of(K8S_ADVISOR, "compute"), passes.first());
        assertTrue(passes.second().isEmpty());
    }

    @Test
    void passes_aSingleKindOfReviewerIsOnePass() throws Exception {
        var onlyDomain = ReviewConvening.passes(GENERALISTS_FIRST, List.of(K8S_ADVISOR), MAPPER.readTree(ORDER_CREW));
        var onlyGeneralist = ReviewConvening.passes(GENERALISTS_FIRST, List.of("compute"), MAPPER.readTree(ORDER_CREW));

        assertEquals(List.of(K8S_ADVISOR), onlyDomain.first());
        assertTrue(onlyDomain.second().isEmpty());
        assertEquals(List.of("compute"), onlyGeneralist.first());
        assertTrue(onlyGeneralist.second().isEmpty());
    }

    @Test
    void passes_withNoResumesEveryReviewerIsAGeneralistAndItIsOnePass() {
        var passes = ReviewConvening.passes(GENERALISTS_FIRST, List.of("a", "b"), null);

        assertEquals(List.of("a", "b"), passes.first());
        assertTrue(passes.second().isEmpty());
    }

    @Test
    void policyReadsTheOrderAndAnythingElseKeepsTogether() {
        assertEquals(ReviewConvening.Order.GENERALISTS_FIRST, ReviewConvening.policy(Optional.of("domain"),
                Optional.of("primary"), Optional.of("always"), Optional.of(" generalistsFirst ")).order());
        for (var value : List.of(Optional.of("together"), Optional.of("bogus"), Optional.<String>empty())) {
            assertEquals(ReviewConvening.Order.TOGETHER, ReviewConvening.policy(Optional.of("domain"),
                    Optional.of("primary"), Optional.of("always"), value).order());
        }
        assertEquals(ReviewConvening.Order.TOGETHER, ReviewConvening.policy(
                Optional.of("domain"), Optional.of("primary")).order());
    }

    @Test
    void tokensAreLowerCaseAlphanumericWordsWithoutOneLetterFragments() {
        assertEquals(Set.of("proxmox", "ve"), ReviewConvening.tokens("Proxmox-VE 8"));
        assertTrue(ReviewConvening.tokens(null).isEmpty());
        assertTrue(ReviewConvening.tokens("").isEmpty());
    }

    private static final String CALC_CREW = """
            [{"name":"proxmox-pve","role":"tooler","domains":["proxmox"],"tools":["proxmox_nodes","workspace_head"]},
             {"name":"k8s-config","role":"tooler","domains":["kubernetes"],"tools":["resources_list","workspace_head"]},
             {"name":"proxmox-advisor","role":"analyst","domains":["proxmox"]},
             {"name":"k8s-advisor","role":"analyst","domains":["kubernetes"]},
             {"name":"compute","role":"analyst","work":"calculate",
              "tools":["execute_code","validate_code","workspace_head"]},
             {"name":"referee","role":"analyst","work":"fact-check"}]
            """;

    private static ReviewConvening.Plan calcPlan(List<String> gatherers, List<String> selected, boolean calculation)
            throws Exception {
        return ReviewConvening.plan(DOMAIN_PRIMARY, MAPPER.readTree(CALC_CREW), List.of("proxmox"), gatherers,
                selected, "Describe the proxmox nodes.", new ReviewConvening.Findings(calculation, false));
    }

    @Test
    void aCalculatingGeneralist_doesNotReviewAnAnswerWithNothingToCalculate() throws Exception {
        var plan = calcPlan(List.of(PROXMOX_PVE), List.of(), false);

        assertEquals(Set.of(PROXMOX_ADVISOR, "referee"), Set.copyOf(plan.circle()),
                "the domain advisor and the generalist fact-checker review; the calculator does not");
    }

    @Test
    void aCalculatingGeneralist_reviewsWhenTheFindingsHoldACalculation() throws Exception {
        var plan = calcPlan(List.of(PROXMOX_PVE), List.of(), true);

        assertEquals(Set.of(PROXMOX_ADVISOR, "referee", "compute"), Set.copyOf(plan.circle()));
    }

    @Test
    void aCalculatingGeneralist_theCoordinatorSelectedStillReviews() throws Exception {
        var plan = calcPlan(List.of("k8s-config"), List.of("compute"), false);

        assertTrue(plan.circle().contains("compute"), "the coordinator's own selection is kept");
    }

    @Test
    void aQuestionNoAnalystsDomainTouches_andNoGeneralistReviews_convenesNobody() throws Exception {
        var crew = MAPPER.readTree("""
                [{"name":"internet-search","role":"tooler"},
                 {"name":"k8s-advisor","role":"analyst","domains":["kubernetes"]},
                 {"name":"compute","role":"analyst","work":"calculate","tools":["execute_code"]}]""");

        var plan = ReviewConvening.plan(DOMAIN_PRIMARY, crew, List.of("weather"), List.of("internet-search"),
                List.of(), "What is the weather?", ReviewConvening.Findings.QUIET);

        assertEquals(ReviewConvening.BASIS_NONE, plan.basis());
        assertTrue(plan.circle().isEmpty());
    }

    @Test
    void aQuestionInAnAnalystsDomain_isNeverLeftWithoutItsFactChecker() throws Exception {
        var plan = ReviewConvening.plan(DOMAIN_PRIMARY, MAPPER.readTree(CALC_CREW), List.of(), List.of("k8s-config"),
                List.of(), "How many namespaces?", ReviewConvening.Findings.QUIET);

        assertTrue(plan.circle().contains(K8S_ADVISOR));
        assertTrue(!ReviewConvening.BASIS_NONE.equals(plan.basis()));
    }

    @Test
    void hasCalculation_isTrueWhenACalculatingAgentGatheredOrACallNamesItsOwnTool() throws Exception {
        var crew = MAPPER.readTree(CALC_CREW);

        assertTrue(ReviewConvening.hasCalculation(crew, List.of("compute"), List.of("x")));
        assertTrue(ReviewConvening.hasCalculation(crew, List.of(PROXMOX_PVE),
                List.of("[CALL key=a/001-execute_code tool=execute_code args=x]")));
    }

    @Test
    void hasCalculation_isFalseForReadsAndForAToolEveryoneHolds() throws Exception {
        var crew = MAPPER.readTree(CALC_CREW);

        assertTrue(!ReviewConvening.hasCalculation(crew, List.of(PROXMOX_PVE),
                List.of("[CALL key=a/001-proxmox_nodes tool=proxmox_nodes args=x]",
                        "[CALL key=a/002-workspace_head tool=workspace_head args=x]")));
        assertTrue(!ReviewConvening.hasCalculation(MAPPER.readTree(MIXED_CREW), List.of("compute"), List.of()),
                "a crew that declares no calculating work has no calculation to find");
        assertTrue(!ReviewConvening.hasCalculation(null, null, List.of("[CALL tool=execute_code]")));
    }

    @Test
    void aDissentNeverLeavesAnUnmatchedAnswerWithNobody() throws Exception {
        var crew = MAPPER.readTree("[{\"name\":\"a\",\"role\":\"analyst\",\"domains\":[\"kube\"]}]");
        var dissent = new ReviewConvening.Findings(false, true);

        var withDissent = ReviewConvening.plan(DOMAIN_PRIMARY, crew, List.of("other"), List.of(), List.of(), "q", dissent);
        var withoutDissent = ReviewConvening.plan(DOMAIN_PRIMARY, crew, List.of("other"), List.of(), List.of(), "q",
                ReviewConvening.Findings.QUIET);

        assertEquals(ReviewConvening.BASIS_FALLBACK_ALL, withDissent.basis(), "every analyst reviews a dissent");
        assertEquals(ReviewConvening.BASIS_NONE, withoutDissent.basis());
    }

    @Test
    void aCrewWhoseAnalystsDeclareNoDomain_keepsEveryAnalystReviewingWhetherOrNotAllAgree() throws Exception {
        var crew = MAPPER.readTree("[{\"name\":\"a\",\"role\":\"analyst\"},{\"name\":\"b\",\"role\":\"analyst\"}]");

        var agree = ReviewConvening.plan(DOMAIN_SELECTED, crew, List.of("x"), List.of(), List.of(), "q",
                ReviewConvening.Findings.QUIET);
        var dissent = ReviewConvening.plan(DOMAIN_SELECTED, crew, List.of("x"), List.of(), List.of(), "q",
                new ReviewConvening.Findings(false, true));

        assertEquals(ReviewConvening.BASIS_FALLBACK_ALL, agree.basis());
        assertEquals(ReviewConvening.BASIS_FALLBACK_ALL, dissent.basis());
    }

    @Test
    void when_absentIsAlways_validValuesParse_invalidFallsBackToAlways() {
        assertEquals(ReviewConvening.When.ALWAYS, ReviewConvening.when(Optional.empty()));
        assertEquals(ReviewConvening.When.ALWAYS, ReviewConvening.when(Optional.of(" ")));
        assertEquals(ReviewConvening.When.ALWAYS, ReviewConvening.when(Optional.of("always")));
        assertEquals(ReviewConvening.When.DISAGREEMENT, ReviewConvening.when(Optional.of(" Disagreement ")));
        assertEquals(ReviewConvening.When.NEVER, ReviewConvening.when(Optional.of("never")));
        assertEquals(ReviewConvening.When.ALWAYS, ReviewConvening.when(Optional.of("bogus")));
        assertEquals(ReviewConvening.Policy.LEGACY, ReviewConvening.policy(Optional.empty(), Optional.empty(),
                Optional.empty(), Optional.empty(), Optional.of("bogus")));
        assertEquals(ReviewConvening.When.NEVER, ReviewConvening.policy(Optional.empty(), Optional.empty(),
                Optional.empty(), Optional.empty(), Optional.of("never")).when());
    }
}
