package ai.kubemoot.agent.chat;

class ProtocolTextTest {
    @ParameterizedTest
    void emptyAndProtocolOnlyTextIsNoAnswer(String text) {
    }

    @ParameterizedTest
    void textWithAnythingElseIsAnAnswer(String text) {
    }

    @Test
    void aLongUnclosedPairValueIsScannedOnce() {
    }
}
