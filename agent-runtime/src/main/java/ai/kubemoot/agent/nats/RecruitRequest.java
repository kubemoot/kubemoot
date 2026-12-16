package ai.kubemoot.agent.nats;

import com.fasterxml.jackson.databind.ObjectMapper;
import com.fasterxml.jackson.databind.node.ArrayNode;
import com.fasterxml.jackson.databind.node.ObjectNode;

import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.security.NoSuchAlgorithmException;
import java.util.HexFormat;
import java.util.List;
import java.util.Optional;

/**
 * One request for help, in the shape of {@code recruit-request.json}: ids, one purpose sentence and the digest of
 * the person. It has no place for the question, the brief or the person, so none can travel in it. Built with a
 * tree and never with records (GraalVM native).
 */
final class RecruitRequest {

    /** The longest purpose the contract allows. */
    static final int MAX_PURPOSE = 512;
    /** The most templates one seat may name. */
    static final int MAX_TEMPLATES = 4;

    private final ObjectNode json;

    private RecruitRequest(ObjectNode json) {
        this.json = json;
    }

    /**
     * Builds a request. The caller states what it needs and why in one sentence and hashes the person with
     * {@link #hash}; nothing else goes in.
     *
     * @throws IllegalArgumentException when the request breaks the contract: no purpose or one past 512 characters,
     *     a seat with no template or with more than four, a sub-crew with no definition, a requester that is not a digest
     */
    static RecruitRequest of(ObjectMapper mapper, String requestId, String threadId, Optional<String> conversationId,
                             RecruitPolicy.Scope scope, List<String> templates, Optional<String> definition,
                             String purpose, String requesterHash, boolean crewOnlyMemory) {
        require(requestId != null && !requestId.isBlank(), "a request needs an id");
        require(threadId != null && !threadId.isBlank(), "a request serves a thread");
        require(purpose != null && !purpose.isBlank(), "a request states its purpose in one sentence");
        require(purpose.length() <= MAX_PURPOSE, "the purpose is at most " + MAX_PURPOSE + " characters");
        require(requesterHash != null && requesterHash.matches("[0-9a-f]{64}"), "the requester is a SHA-256 digest");
        ObjectNode n = mapper.createObjectNode();
        n.put("requestId", requestId);
        n.put("threadId", threadId);
        conversationId.filter(c -> !c.isBlank()).ifPresent(c -> n.put("conversationId", c));
        n.put("scope", scope.wire());
        if (scope == RecruitPolicy.Scope.AGENT) {
            require(templates != null && !templates.isEmpty() && templates.size() <= MAX_TEMPLATES,
                    "a seat names one to " + MAX_TEMPLATES + " templates");
            ArrayNode arr = n.putArray("templates");
            templates.forEach(arr::add);
        } else {
            require(definition.filter(d -> !d.isBlank()).isPresent(), "a sub-crew names its definition");
            n.put("definition", definition.orElseThrow());
            if (crewOnlyMemory) {
                n.put("memory", "crew-only");
            }
        }
        n.put("purpose", purpose);
        n.put("requesterHash", requesterHash);
        return new RecruitRequest(n);
    }

    /** The SHA-256 digest of a person, in hexadecimal: the one form the person takes in a request. */
    static String hash(String principal) {
        try {
            byte[] sum = MessageDigest.getInstance("SHA-256").digest(principal.getBytes(StandardCharsets.UTF_8));
            return HexFormat.of().formatHex(sum);
        } catch (NoSuchAlgorithmException e) {
            throw new IllegalStateException("SHA-256 is part of every Java runtime", e);
        }
    }

    String threadId() {
        return json.get("threadId").asText();
    }

    byte[] toBytes(ObjectMapper mapper) {
        try {
            return mapper.writeValueAsBytes(json);
        } catch (com.fasterxml.jackson.core.JsonProcessingException e) {
            throw new IllegalStateException("a request is a tree of strings and always writes", e);
        }
    }

    ObjectNode tree() {
        return json.deepCopy();
    }

    private static void require(boolean ok, String message) {
        if (!ok) {
            throw new IllegalArgumentException(message);
        }
    }
}
