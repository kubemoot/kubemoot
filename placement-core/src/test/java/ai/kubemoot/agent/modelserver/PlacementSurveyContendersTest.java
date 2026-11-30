package ai.kubemoot.agent.modelserver;

import ai.kubemoot.agent.modelserver.LearnedPlacement.Prediction;
import ai.kubemoot.agent.modelserver.PlacementSurvey.Survey;
import ai.kubemoot.agent.modelserver.PlacementSurvey.Surveyed;
import org.junit.jupiter.api.Test;

import java.util.List;
import java.util.Map;
import java.util.Optional;

import static org.junit.jupiter.api.Assertions.*;

/** The options a call may be placed on: the crew's model first, then the measured options of the others. */
class PlacementSurveyContendersTest {

    private static final ServerState SERVER = new ServerState("rig0", "http://rig0", 1, 0, 0, List.of(), true,
            "2026-01-01T00:00:00Z", 32_000, Map.of(), Map.of(), 0L, Map.of(), Map.of());

    private static Surveyed measured(String model, double total) {
        return new Surveyed(model, new ServerSelector.Option(SERVER, true, true, 0.0),
                Optional.of(new Prediction(total, 0, 0, 0)));
    }

    private static Surveyed unmeasured(String model) {
        return new Surveyed(model, new ServerSelector.Option(SERVER, true, true, 0.0), Optional.empty());
    }

    @Test
    void thePreferredModelComesFirstThenTheMeasuredAlternatives() {
        var survey = new Survey("a", List.of(measured("a", 5)), List.of(measured("b", 3), unmeasured("c")));
        var contenders = survey.contenders().orElseThrow();
        assertEquals(List.of("a", "b"), contenders.stream().map(Surveyed::model).toList());
    }

    @Test
    void anUnmeasuredOptionOfThePreferredModelMeansNoOpinion() {
        var survey = new Survey("a", List.of(measured("a", 5), unmeasured("a")), List.of(measured("b", 3)));
        assertTrue(survey.contenders().isEmpty());
        assertTrue(survey.soonest().isEmpty());
    }

    @Test
    void theSoonestWinsAndThePreferredModelKeepsATie() {
        var survey = new Survey("a", List.of(measured("a", 5)), List.of(measured("b", 5), measured("c", 2)));
        assertEquals("c", survey.soonest().orElseThrow().model());
        var tie = new Survey("a", List.of(measured("a", 5)), List.of(measured("b", 5)));
        assertEquals("a", tie.soonest().orElseThrow().model());
    }

    @Test
    void aSurveyWithNoOptionsHasNoSoonest() {
        var survey = new Survey("a", List.of());
        assertTrue(survey.contenders().orElseThrow().isEmpty());
        assertTrue(survey.soonest().isEmpty());
    }
}
