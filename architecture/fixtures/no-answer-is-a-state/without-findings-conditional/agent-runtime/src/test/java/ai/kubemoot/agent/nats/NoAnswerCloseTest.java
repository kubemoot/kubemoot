package ai.kubemoot.agent.nats;

class NoAnswerCloseTest {
    @ParameterizedTest
    void aProtocolOnlySynthesisIsNeverPublished(String synthesis) {
    }

    @ParameterizedTest
    void whenNoContributionHasAFindingThereIsNoSynthesisCall(String contribution) {
    }

    @Test
    void aFailedSynthesisWithNothingFoundClosesAsNotAnswered() {
    }

    @Test
    void theCeilingWithNothingFoundClosesAsNotAnswered() {
    }

    @Test
    void aCallToAnotherCrewWithoutAnAnswerIsNoFinding() {
    }

    @Test
    void oneContributionWithFindingsRunsSynthesisWhichIsToldOfTheOther() {
    }
}
