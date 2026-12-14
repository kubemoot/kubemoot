package kubemoot.ai.mcpgateway.authz;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;

import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.security.NoSuchAlgorithmException;
import java.time.Clock;
import java.time.Duration;
import java.time.Instant;
import java.util.Base64;
import java.util.HexFormat;
import java.util.Map;
import java.util.concurrent.ConcurrentHashMap;

/**
 * The {@link WorkloadVerifier} for Kubernetes ServiceAccount tokens. A token is valid when the API
 * server's TokenReview accepts it for this gateway's audience, so a token minted for the API
 * server, the Moot store or any other service is refused. A verified token is remembered by the
 * hash of the token (never the token) until the shorter of its own expiry and a short ceiling, so
 * a burst of calls costs one review. The registry is looked up on every call and is not cached
 * here: a change of the crew takes effect at once.
 */
public class TokenReviewVerifier implements WorkloadVerifier {

    private static final String USER_PREFIX = "system:serviceaccount:";
    private static final int DEFAULT_MAX_ENTRIES = 4096;

    private final TokenReviewer reviewer;
    private final String audience;
    private final ObjectMapper mapper;
    private final Clock clock;
    private final Duration ceiling;
    private final int maxEntries;
    private final Map<String, Entry> verified = new ConcurrentHashMap<>();

    public TokenReviewVerifier(TokenReviewer reviewer, String audience, ObjectMapper mapper, Clock clock, Duration ceiling) {
        this(reviewer, audience, mapper, clock, ceiling, DEFAULT_MAX_ENTRIES);
    }

    TokenReviewVerifier(TokenReviewer reviewer, String audience, ObjectMapper mapper, Clock clock, Duration ceiling,
                        int maxEntries) {
        this.maxEntries = maxEntries;
        this.reviewer = reviewer;
        this.audience = audience;
        this.mapper = mapper;
        this.clock = clock;
        this.ceiling = ceiling;
    }

    private record Entry(Identity identity, Instant until) {
    }

    @Override
    public Identity verify(String bearerToken) throws Refusal {
        String key = hash(bearerToken);
        Instant now = clock.instant();
        Entry hit = verified.get(key);
        if (hit != null && now.isBefore(hit.until())) {
            return hit.identity();
        }
        Identity identity = review(bearerToken);
        remember(key, identity, bearerToken, now);
        return identity;
    }

    private Identity review(String token) throws Refusal {
        TokenReviewer.Review review = reviewer.review(token, audience);
        if (!review.authenticated() || !review.audiences().contains(audience)) {
            throw new Refusal(401, "refused: the token is not valid for the audience " + audience
                    + "; an agent presents a ServiceAccount token projected for it");
        }
        Identity identity = serviceAccount(review.userName());
        if (identity == null) {
            throw new Refusal(401, "refused: the token does not belong to a ServiceAccount");
        }
        return identity;
    }

    static Identity serviceAccount(String userName) {
        if (!userName.startsWith(USER_PREFIX)) {
            return null;
        }
        String[] parts = userName.substring(USER_PREFIX.length()).split(":", -1);
        if (parts.length != 2 || parts[0].isEmpty() || parts[1].isEmpty()) {
            return null;
        }
        return new Identity(parts[0], parts[1]);
    }

    private void remember(String key, Identity identity, String token, Instant now) {
        Instant expiry = expiryOf(token);
        if (expiry == null) {
            return;
        }
        Instant until = now.plus(ceiling);
        if (expiry.isBefore(until)) {
            until = expiry;
        }
        if (!until.isAfter(now)) {
            return;
        }
        if (verified.size() >= maxEntries) {
            makeRoom(now);
        }
        verified.put(key, new Entry(identity, until));
    }

    /** Drops the entries that expired, then, if the cache is still full, the one that expires first; never the whole cache. */
    private void makeRoom(Instant now) {
        verified.values().removeIf(entry -> !now.isBefore(entry.until()));
        while (verified.size() >= maxEntries) {
            verified.entrySet().stream().min(java.util.Comparator.comparing(e -> e.getValue().until()))
                .ifPresentOrElse(oldest -> verified.remove(oldest.getKey()), verified::clear);
        }
    }

    /** The {@code exp} claim of a token the API server has already accepted, or null when it has none. */
    Instant expiryOf(String token) {
        String[] parts = token.split("\\.", -1);
        if (parts.length != 3) {
            return null;
        }
        try {
            JsonNode claims = mapper.readTree(Base64.getUrlDecoder().decode(parts[1]));
            return claims.path("exp").canConvertToLong() && claims.path("exp").asLong() > 0
                    ? Instant.ofEpochSecond(claims.path("exp").asLong()) : null;
        } catch (java.io.IOException | IllegalArgumentException e) {
            return null;
        }
    }

    private static String hash(String token) {
        try {
            return HexFormat.of().formatHex(MessageDigest.getInstance("SHA-256").digest(token.getBytes(StandardCharsets.UTF_8)));
        } catch (NoSuchAlgorithmException e) {
            throw new IllegalStateException("SHA-256 is unavailable", e);
        }
    }

    /** The number of verified tokens held, for tests. */
    int cached() {
        return verified.size();
    }
}
