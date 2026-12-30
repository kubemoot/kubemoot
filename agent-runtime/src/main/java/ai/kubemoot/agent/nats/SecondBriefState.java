package ai.kubemoot.agent.nats;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.node.ArrayNode;
import java.util.ArrayList;
import java.util.List;
import java.util.Set;
import java.util.TreeSet;

/**
 * The one second brief of a thread's current question: what was asked of whom, which of them reported,
 * and the tokens of the call that asked. The live coordinator and the log's reducer each hold one. All
 * methods are synchronized.
 */
final class SecondBriefState {

    /** What one agent is asked again: the task, what its first report showed and what stayed unverified. */
    record Ask(String agent, String task, String shown, String missing) {
    }

    private static final String FIELD_AGENT = "agent";
    private static final String FIELD_TASK = "task";
    private static final String FIELD_SHOWN = "shown";
    private static final String FIELD_MISSING = "missing";

    private static final Set<String> WITHOUT_REPORT = Set.of(CoordinatorWire.FAILURE, CoordinatorWire.STAND_ASIDE,
            DiscussionOrchestrator.MSG_DECLINE);

    private List<Ask> asks = List.of();
    private final Set<String> reported = new TreeSet<>();
    private long tokensIn;
    private long tokensOut;

    /** Takes the question's one second brief; false when it was taken or {@code wanted} asks nothing. */
    synchronized boolean claim(List<Ask> wanted, long in, long out) {
        if (taken() || wanted.isEmpty()) {
            return false;
        }
        asks = List.copyOf(wanted);
        tokensIn = in;
        tokensOut = out;
        return true;
    }

    synchronized boolean taken() {
        return !asks.isEmpty();
    }

    synchronized List<Ask> asks() {
        return asks;
    }

    /**
     * A turn of {@code agent} ended with {@code signal}: it reported when it was asked and it neither stood
     * aside nor failed. The name of the signal alone decides, so the log rebuilds the same answer.
     */
    synchronized void signalled(String agent, String signal) {
        if (asks.stream().anyMatch(a -> a.agent().equals(agent)) && !WITHOUT_REPORT.contains(signal)) {
            reported.add(agent);
        }
    }

    synchronized boolean reported(String agent) {
        return reported.contains(agent);
    }

    synchronized int reportedCount() {
        return reported.size();
    }

    synchronized long tokensIn() {
        return tokensIn;
    }

    synchronized long tokensOut() {
        return tokensOut;
    }

    /** A new question on the thread has a second brief of its own. */
    synchronized void reset() {
        asks = List.of();
        reported.clear();
        tokensIn = 0;
        tokensOut = 0;
    }

    void copyFrom(SecondBriefState other) {
        synchronized (other) {
            synchronized (this) {
                asks = other.asks;
                reported.clear();
                reported.addAll(other.reported);
                tokensIn = other.tokensIn;
                tokensOut = other.tokensOut;
            }
        }
    }

    /** Writes the asks into a log event's list. */
    void writeTo(ArrayNode listed) {
        asks().forEach(a -> listed.addObject().put(FIELD_AGENT, a.agent()).put(FIELD_TASK, a.task())
                .put(FIELD_SHOWN, a.shown()).put(FIELD_MISSING, a.missing()));
    }

    /** The asks a log event or a tool call lists, each field as sent. */
    static List<Ask> read(JsonNode listed) {
        var out = new ArrayList<Ask>();
        listed.forEach(n -> out.add(new Ask(text(n, FIELD_AGENT), text(n, FIELD_TASK), text(n, FIELD_SHOWN),
                text(n, FIELD_MISSING))));
        return out;
    }

    private static String text(JsonNode node, String field) {
        return node.path(field).asText("").strip();
    }
}
