package ai.kubemoot.agent.nats;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.node.ArrayNode;
import java.util.ArrayList;
import java.util.HashMap;
import java.util.List;
import java.util.Map;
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

    static final String FIELD_AGENT = "agent";
    static final String FIELD_TASK = "task";
    static final String FIELD_SHOWN = "shown";
    static final String FIELD_MISSING = "missing";

    private static final Set<String> WITHOUT_REPORT = Set.of(CoordinatorWire.FAILURE, CoordinatorWire.STAND_ASIDE,
            DiscussionOrchestrator.MSG_DECLINE);

    /** A finding an asked agent held before the second brief: its kind (agree, concern, block) and agent. */
    private record Report(String kind, String agent) {
    }

    private final Map<Report, String> earlier = new HashMap<>();
    private final Map<Report, String> earlierMessageIds = new HashMap<>();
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

    /** Keeps the text of the finding {@code agent} held before it was asked again; a null or blank one is none. */
    synchronized void keepEarlier(String kind, String agent, String text) {
        if (text != null && !text.isBlank()) {
            earlier.put(new Report(kind, agent), text);
        }
    }

    /** {@code now} with the earlier finding ahead of it, once. */
    synchronized String withEarlier(String kind, String agent, String now) {
        var first = earlier.get(new Report(kind, agent));
        return first == null || now.contains(first) ? now : first + SecondBrief.REPORT_BREAK + now;
    }

    /** From the log: the message that carried the finding {@code agent} held when it was asked again. */
    synchronized void earlierMessage(String kind, String agent, String messageId) {
        if (messageId != null && !messageId.isEmpty()) {
            earlierMessageIds.put(new Report(kind, agent), messageId);
        }
    }

    synchronized boolean isEarlierMessage(String kind, String agent, String messageId) {
        return messageId.equals(earlierMessageIds.get(new Report(kind, agent)));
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
        earlier.clear();
        earlierMessageIds.clear();
        tokensIn = 0;
        tokensOut = 0;
    }

    /** Takes what {@code other} holds. Only one of the two is locked at a time, so no lock order can deadlock. */
    void copyFrom(SecondBriefState other) {
        take(other.detached());
    }

    /** A copy of what this holds now, taken under its own lock; nothing else refers to it. */
    private synchronized SecondBriefState detached() {
        var copy = new SecondBriefState();
        copy.asks = asks;
        copy.earlier.putAll(earlier);
        copy.earlierMessageIds.putAll(earlierMessageIds);
        copy.reported.addAll(reported);
        copy.tokensIn = tokensIn;
        copy.tokensOut = tokensOut;
        return copy;
    }

    private synchronized void take(SecondBriefState from) {
        asks = from.asks;
        earlier.clear();
        earlier.putAll(from.earlier);
        earlierMessageIds.clear();
        earlierMessageIds.putAll(from.earlierMessageIds);
        reported.clear();
        reported.addAll(from.reported);
        tokensIn = from.tokensIn;
        tokensOut = from.tokensOut;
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
