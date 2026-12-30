package ai.kubemoot.agent.nats;

final class CoordinatorWire {
    static final String NO_DATA = "no_data";
    static final String NO_ANSWER = "no_answer";
    static final String CAPACITY = "capacity";
    static final String INFRASTRUCTURE = "infrastructure";

    static boolean isUnanswered(String outcome) {
        return NO_ANSWER.equals(outcome) || NO_DATA.equals(outcome)
                || CAPACITY.equals(outcome) || INFRASTRUCTURE.equals(outcome);
    }
}
