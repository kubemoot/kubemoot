package ai.kubemoot.agent.nats;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;

import java.io.IOException;
import java.util.ArrayList;
import java.util.List;
import java.util.Optional;
import java.util.Set;

/**
 * Where a request for help stands, as the operator publishes it on the crew's lifecycle subject. The coordinator
 * reads the state (a seat is Ready, the request was refused, the thread settled first) and acts on it: it never
 * waits a set time for help. A request that ends without help is answered best effort with what the table has.
 * Parsed with readTree only (GraalVM native).
 */
final class RecruitStatus {

    /** The messageType of the operator's status message. */
    static final String MESSAGE_TYPE = "recruit_status";

    private static final Set<String> FINAL = Set.of("Retired", "Promoted", "Refused", "Failed");

    private final String requestId;
    private final String threadId;
    private final String phase;
    private final String reason;
    private final List<String> agents;
    private final String crew;

    private RecruitStatus(String requestId, String threadId, String phase, String reason, List<String> agents,
                          String crew) {
        this.requestId = requestId;
        this.threadId = threadId;
        this.phase = phase;
        this.reason = reason;
        this.agents = agents;
        this.crew = crew;
    }

    /** The status a message carries, or empty when it is no recruit status or is unreadable. */
    static Optional<RecruitStatus> parse(ObjectMapper mapper, byte[] data) {
        try {
            return parse(mapper.readTree(data));
        } catch (IOException e) {
            return Optional.empty();
        }
    }

    /** The status a message tree carries, or empty when it is no recruit status or is unreadable. */
    static Optional<RecruitStatus> parse(JsonNode n) {
        if (n == null || !MESSAGE_TYPE.equals(n.path("messageType").asText())) {
            return Optional.empty();
        }
        JsonNode body = n.path("metadata");
        String requestId = body.path("requestId").asText("");
        String phase = body.path("phase").asText("");
        if (requestId.isEmpty() || phase.isEmpty()) {
            return Optional.empty();
        }
        List<String> agents = new ArrayList<>();
        body.path("agents").forEach(a -> agents.add(a.asText()));
        return Optional.of(new RecruitStatus(requestId, body.path("threadId").asText(""), phase,
                body.path("reason").asText(""), List.copyOf(agents), body.path("crew").asText("")));
    }

    String requestId() {
        return requestId;
    }

    String threadId() {
        return threadId;
    }

    String phase() {
        return phase;
    }

    String reason() {
        return reason;
    }

    /** The independent sub-crew the request formed, empty for a seat. */
    String crew() {
        return crew;
    }

    List<String> agents() {
        return agents;
    }

    /** True once the recruits can take part: from the next round. */
    boolean isReady() {
        return "Ready".equals(phase);
    }

    /** True when the request ended without help (refused, failed, retired): answer with what the table has. */
    boolean endedWithoutHelp() {
        return FINAL.contains(phase) && !"Promoted".equals(phase);
    }
}
