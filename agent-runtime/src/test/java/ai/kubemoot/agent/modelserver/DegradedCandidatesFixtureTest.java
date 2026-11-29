package ai.kubemoot.agent.modelserver;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import org.junit.jupiter.api.Test;

import java.nio.file.Files;
import java.nio.file.Path;
import java.util.ArrayList;
import java.util.List;
import java.util.Optional;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;

/**
 * The runtime's half of the rule for a phase no model fully serves: it reads the list the
 * operator publishes, and may use only the best tier (the candidates lacking the fewest
 * capabilities). The operator's tests build the same list from testdata/degraded-candidates.json.
 */
class DegradedCandidatesFixtureTest {

    private static final ObjectMapper MAPPER = new ObjectMapper();

    private static JsonNode cases() throws Exception {
        return MAPPER.readTree(Files.readString(Path.of("..", "testdata", "degraded-candidates.json"))).path("cases");
    }

    @Test
    void thePublishedListOfEveryCaseYieldsItsTier() throws Exception {
        assertTrue(cases().size() > 0);
        for (JsonNode c : cases()) {
            var parsed = ModelCandidates.parse(Optional.of(c.path("published").toString()), MAPPER);
            List<String> tier = new ArrayList<>();
            ModelCandidates.bestTier(parsed.ranked()).forEach(cand -> tier.add(cand.model()));
            List<String> want = new ArrayList<>();
            c.path("tier").forEach(m -> want.add(m.asText()));
            assertEquals(want, tier, c.path("name").asText());
        }
    }

    @Test
    void everyPublishedCandidateKeepsWhatItLacks() throws Exception {
        for (JsonNode c : cases()) {
            var parsed = ModelCandidates.parse(Optional.of(c.path("published").toString()), MAPPER);
            for (JsonNode p : c.path("published")) {
                List<String> want = new ArrayList<>();
                p.path("unmet").forEach(u -> want.add(u.asText()));
                assertEquals(want, parsed.unmetOf(p.path("model").asText()), c.path("name").asText());
            }
        }
    }

    private static ModelCandidates degraded() {
        return new ModelCandidates(List.of(
                new ModelCandidates.Candidate("caller", 10, List.of()),
                new ModelCandidates.Candidate("big", 50, List.of("tool-calling"))));
    }

    @Test
    void aHigherScoringModelThatMeetsLessIsNeverAnAlternative() {
        var ranking = degraded().rank("caller", 100, 0, m -> 0L);
        assertEquals("caller", ranking.preferred());
        assertTrue(ranking.alternatives().isEmpty(), "within the tolerance, but it lacks tool-calling: " + ranking.alternatives());
    }

    @Test
    void measuredQualityOnlyChoosesWithinTheBestTierOfTheAvailableModels() {
        var candidates = degraded();
        QualityBlend.Scoring both = new QualityBlend.Scoring("gather", m -> true, m -> Optional.of(m),
                (build, work) -> Optional.of(new QualityBlend.Evidence(10, build.equals("big") ? 10 : 1)),
                5, false);
        assertEquals("caller", candidates.rank("caller", 100, 0, m -> 0L, both).preferred(),
                "evidence for the lesser model does not outrank a model that meets the requirement");

        QualityBlend.Scoring onlyBig = new QualityBlend.Scoring("gather", "big"::equals, m -> Optional.of(m),
                (build, work) -> Optional.of(new QualityBlend.Evidence(10, 10)), 5, false);
        assertEquals("big", candidates.rank("caller", 10, 0, m -> 0L, onlyBig).preferred(),
                "when only the lesser model is available, it is the best there is");
    }

    @Test
    void noCandidatesOrNoRequirementLeavesTheTierAsItIs() {
        assertTrue(ModelCandidates.bestTier(List.of()).isEmpty());
        var plain = List.of(new ModelCandidates.Candidate("a", 1), new ModelCandidates.Candidate("b", 2));
        assertEquals(plain, ModelCandidates.bestTier(plain));
        assertTrue(ModelCandidates.none().unmetOf("x").isEmpty());
    }
}
