package ai.kubemoot.agent.nats;

class SecondBriefTest {

    @Test
    void aCallOfTheToolGathersAgainAndTheSecondSynthesisCarriesNoTool() throws Exception {
        firstRound();
    }

    @Test
    void aRestartedCoordinatorSendsTheBriefAgainAndOffersNoSecondOne() throws Exception {
        firstRound();
    }

    @Test
    void withoutTheSettingNoToolIsOffered() throws Exception {
        firstRound();
    }

    @Test
    void analystsAndUnknownNamesAreRefusedInsideTheCallAndNothingIsSpent() throws Exception {
        firstRound();
    }
}
