package kubemoot.ai.mcpgateway.authz;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;

import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.security.NoSuchAlgorithmException;
import java.time.Clock;
import java.time.Duration;
import java.time.Instant;
import java.util.Base64;
import java.util.Comparator;
import java.util.HexFormat;
import java.util.Map;
import java.util.concurrent.ConcurrentHashMap;

/**
 * The {@link WorkloadVerifier} for Kubernetes ServiceAccount tokens. A token is valid when the API
 * server's TokenReview accepts it for this gateway's audience, so a token minted for the API
 * server, the Moot store or any other service is refused, and so is the token of a deleted account
 * or pod. A verified token is remembered by its hash (never the token) for at most
 * {@link #MAX_REMEMBERED}, and never past its own expiry, so a burst of calls costs one review. A
 * refused token is not remembered. The callers list is read on every request and is not cached here:
 * a change of a crew takes effect at once.
 */
public class TokenReviewVerifier implements WorkloadVerifier {

    /** The longest a verified token is remembered: how late a deleted account can still be served. */
    static final Duration MAX_REMEMBERED = Duration.ofSeconds(60);
    private static final int DEFAULT_MAX_ENTRIES = 4096;

    private final TokenReviewer reviewer;
    private final String audience;
    private final ObjectMapper mapper;
    private final Clock clock;
    private final int maxEntries;
    private final Map<String, Entry> verified = new ConcurrentHashMap<>();

    public TokenReviewVerifier(TokenReviewer reviewer, String audience, ObjectMapper mapper, Clock clock) {
        this(reviewer, audience, mapper, clock, DEFAULT_MAX_ENTRIES);
    }

    TokenReviewVerifier(TokenReviewer reviewer, String audience, ObjectMapper mapper, Clock clock, int maxEntries) {
        this.reviewer = reviewer;
        this.audience = audience;
        this.mapper = mapper;
        this.clock = clock;
        this.maxEntries = maxEntries;
    }

    private record Entry(Identity identity, Instant until) {
    }

    @Override
    public Identity verify(String bearerToken) {
        String key = hash(bearerToken);
        Instant now = clock.instant();
        Entry hit = verified.get(key);
        if (hit != null && now.isBefore(hit.until())) {
            return hit.identity();
        }
        verified.remove(key);
        Identity identity = review(bearerToken);
        remember(key, identity, bearerToken, now);
        return identity;
    }

    private Identity review(String token) {
        TokenReviewer.Review review = reviewer.review(token, audience);
        if (!review.authenticated() || !review.audiences().contains(audience)) {
            throw new Refusal(401, "refused: the token is not valid for the audience " + audience
                    + " (it is expired, was issued for another service, or its account or pod is gone)");
        }
        Identity identity = Identity.of(review.userName());
        if (identity == null) {
            throw new Refusal(401, "refused: the token does not belong to a ServiceAccount");
        }
        return identity;
    }

    private void remember(String key, Identity identity, String token, Instant now) {
        Instant expiry = expiryOf(token);
        if (expiry == null) {
            return;
        }
        Instant ceiling = now.plus(MAX_REMEMBERED);
        Instant until = expiry.isBefore(ceiling) ? expiry : ceiling;
        if (!until.isAfter(now)) {
            return;
        }
        if (verified.size() >= maxEntries) {
            makeRoom(now);
        }
        verified.put(key, new Entry(identity, until));
    }

    /** Drops the entries that expired, then, while the cache is still full, the one that expires first. */
    private void makeRoom(Instant now) {
        verified.values().removeIf(entry -> !now.isBefore(entry.until()));
        while (verified.size() >= maxEntries) {
            verified.entrySet().stream().min(Comparator.comparing(e -> e.getValue().until()))
                    .ifPresentOrElse(oldest -> verified.remove(oldest.getKey()), verified::clear);
        }
    }

    /** The {@code exp} claim of a token the API server has accepted, or null when it has none. */
    Instant expiryOf(String token) {
        String[] parts = token.split("\\.", -1);
        if (parts.length != 3) {
            return null;
        }
        try {
            JsonNode exp = mapper.readTree(Base64.getUrlDecoder().decode(parts[1])).path("exp");
            return exp.canConvertToLong() && exp.asLong() > 0 ? Instant.ofEpochSecond(exp.asLong()) : null;
        } catch (IOException | IllegalArgumentException e) {
            return null;
        }
    }

    private static String hash(String token) {
        try {
            return HexFormat.of().formatHex(
                    MessageDigest.getInstance("SHA-256").digest(token.getBytes(StandardCharsets.UTF_8)));
        } catch (NoSuchAlgorithmException e) {
            throw new IllegalStateException("SHA-256 is unavailable", e);
        }
    }

    /** The number of verified tokens held, for tests. */
    int cached() {
        return verified.size();
    }
}
