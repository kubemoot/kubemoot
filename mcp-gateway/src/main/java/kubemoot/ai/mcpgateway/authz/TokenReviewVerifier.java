package kubemoot.ai.mcpgateway.authz;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;

import java.io.IOException;
import java.time.Clock;
import java.time.Duration;
import java.time.Instant;
import java.util.Base64;
import java.util.Comparator;
import java.util.Map;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.CompletionException;
import java.util.concurrent.ConcurrentHashMap;
import java.util.concurrent.Semaphore;

/**
 * The {@link WorkloadVerifier} for Kubernetes ServiceAccount tokens. A token is valid when the API
 * server's TokenReview accepts it for this gateway's audience, so a token minted for the API
 * server, the Moot store or any other service is refused, and so is the token of a deleted account
 * or pod. A verified token is remembered by its hash (never the token) for at most
 * {@link #MAX_REMEMBERED}, and never past its own expiry, so a burst of calls costs one review. A
 * refused token is remembered for {@link #REFUSAL_REMEMBERED}, and at most {@link #MAX_REVIEWS}
 * reviews run at once, so no pod can flood the API server; a request past that is refused with 503.
 * Calls that arrive with one token while it is being reviewed share that review.
 * The callers list is read on every request and is not cached here:
 * a change of a crew takes effect at once.
 */
public class TokenReviewVerifier implements WorkloadVerifier {

    /** The longest a verified token is remembered: how late a deleted account can still be served. */
    static final Duration MAX_REMEMBERED = Duration.ofSeconds(60);
    /** How long a refused token is answered from memory. */
    static final Duration REFUSAL_REMEMBERED = Duration.ofSeconds(5);
    /** The most reviews that run at once. */
    static final int MAX_REVIEWS = 32;
    private static final int DEFAULT_MAX_ENTRIES = 4096;

    private final TokenReviewer reviewer;
    private final String audience;
    private final ObjectMapper mapper;
    private final Clock clock;
    private final int maxEntries;
    private final Map<String, Entry> verified = new ConcurrentHashMap<>();
    private final Map<String, Denial> refused = new ConcurrentHashMap<>();
    private final Semaphore reviews = new Semaphore(MAX_REVIEWS);
    /** The review that is running for a token hash. */
    private final Map<String, CompletableFuture<Identity>> running = new ConcurrentHashMap<>();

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

    private interface Held {
        Instant until();
    }

    private record Entry(Identity identity, Instant until) implements Held {
    }

    private record Denial(Refusal refusal, Instant until) implements Held {
    }

    @Override
    public Identity verify(String bearerToken) {
        String key = BearerToken.digestHex(bearerToken);
        Instant now = clock.instant();
        Entry hit = verified.get(key);
        if (hit != null && now.isBefore(hit.until())) {
            return hit.identity();
        }
        verified.remove(key);
        refuseAgain(key, now);
        return sharedReview(key, bearerToken, now);
    }

    private Identity sharedReview(String key, String token, Instant now) {
        CompletableFuture<Identity> mine = new CompletableFuture<>();
        CompletableFuture<Identity> first = running.putIfAbsent(key, mine);
        if (first != null) {
            return outcomeOf(first);
        }
        try {
            Identity identity = reviewWithinBound(key, token, now);
            remember(key, identity, token, now);
            mine.complete(identity);
            return identity;
        } catch (RuntimeException e) {
            mine.completeExceptionally(e);
            throw e;
        } finally {
            // Only an Error leaves it open: no waiter is left waiting.
            mine.completeExceptionally(new Refusal(503, "refused: the caller could not be verified"));
            running.remove(key, mine);
        }
    }

    private static Identity outcomeOf(CompletableFuture<Identity> review) {
        try {
            return review.join();
        } catch (CompletionException e) {
            if (e.getCause() instanceof Refusal refusal) {
                throw new Refusal(refusal.status(), refusal.getMessage());
            }
            throw e;
        }
    }

    private void refuseAgain(String key, Instant now) {
        Denial denial = refused.get(key);
        if (denial == null) {
            return;
        }
        if (now.isBefore(denial.until())) {
            throw new Refusal(denial.refusal().status(), denial.refusal().getMessage());
        }
        refused.remove(key);
    }

    private Identity reviewWithinBound(String key, String token, Instant now) {
        if (!reviews.tryAcquire()) {
            throw new Refusal(503, "refused: the caller could not be verified, because " + MAX_REVIEWS
                    + " token reviews are already running");
        }
        try {
            return review(token);
        } catch (Refusal refusal) {
            // Only a verdict on the token is remembered; a review that could not be made is not one.
            if (refusal.status() == 401) {
                put(refused, key, new Denial(refusal, now.plus(REFUSAL_REMEMBERED)), now);
            }
            throw refusal;
        } finally {
            reviews.release();
        }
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
        if (until.isAfter(now)) {
            put(verified, key, new Entry(identity, until), now);
        }
    }

    /** Puts an entry, first dropping the expired ones and, while still full, the one that expires first. */
    private <T extends Held> void put(Map<String, T> cache, String key, T entry, Instant now) {
        if (cache.size() >= maxEntries) {
            cache.values().removeIf(held -> !now.isBefore(held.until()));
        }
        while (cache.size() >= maxEntries) {
            cache.entrySet().stream().min(Comparator.comparing((Map.Entry<String, T> e) -> e.getValue().until()))
                    .ifPresentOrElse(oldest -> cache.remove(oldest.getKey()), cache::clear);
        }
        cache.put(key, entry);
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

    /** The number of verified tokens held, for tests. */
    int cached() {
        return verified.size();
    }

    /** The number of refused tokens held, for tests. */
    int refusedCached() {
        return refused.size();
    }
}
