package ai.kubemoot.agent.nats;

final class CoordinatorWire {
    static final String NO_DATA = "no_data";
    static final String NO_ANSWER = "no_answer";

    static boolean isUnanswered(String outcome) {
        return NO_ANSWER.equals(outcome) || NO_DATA.equals(outcome);
    }
}
