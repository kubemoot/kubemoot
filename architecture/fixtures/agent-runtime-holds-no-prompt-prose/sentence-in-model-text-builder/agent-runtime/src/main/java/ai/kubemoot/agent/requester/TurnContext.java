package ai.kubemoot.agent.requester;

final class TurnContext {
    static final String LINE = "Today is the day the question arrived";

    static String line(String date) {
        return LINE + " " + date;
    }
}
