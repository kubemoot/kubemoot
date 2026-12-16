package kubemoot.ai.mcpgateway.model;

import java.time.Instant;

/**
 * One person's token for one upstream call. It lives in a local variable for that call and is
 * never stored, cached, logged, serialized or printed: {@code toString} redacts it.
 */
public record CallerToken(String value, Instant expiresAt) {

    public CallerToken {
        if (value == null || value.isBlank() || value.chars().anyMatch(c -> c < 0x21 || c > 0x7e)) {
            throw new IllegalArgumentException("Token must be a single printable ASCII word");
        }
    }

    /** Header on which a crew's agent presents its projected ServiceAccount token, for a server that takes one. */
    public static final String CREW_HEADER = "X-Kubemoot-Crew-Token";

    /** The crew's token a header value holds, or null when there is none or it is not a single word. */
    public static CallerToken ofCrewHeader(String value) {
        if (value == null || value.isBlank()) {
            return null;
        }
        try {
            return new CallerToken(value.strip(), null);
        } catch (IllegalArgumentException e) {
            return null;
        }
    }

    public boolean expired(Instant now) {
        return expiresAt != null && !expiresAt.isAfter(now);
    }

    @Override
    public String toString() {
        return "CallerToken[value=<redacted>, expiresAt=" + expiresAt + "]";
    }
}
