package kubemoot.ai.mcpgateway.authz;

import com.fasterxml.jackson.databind.ObjectMapper;
import org.junit.jupiter.api.Test;

import java.nio.charset.StandardCharsets;
import java.time.Clock;
import java.time.Duration;
import java.time.Instant;
import java.time.ZoneOffset;
import java.util.Base64;
import java.util.List;
import java.util.concurrent.atomic.AtomicInteger;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertNull;
import static org.junit.jupiter.api.Assertions.assertThrows;

/** A token is valid for the gateway's audience only, is reviewed once while it is remembered, and never outlives its expiry. */
class TokenReviewVerifierTest {

    private static final String AUDIENCE = "kubemoot-mcp-gateway";
    private static final String USER = "system:serviceaccount:ns:pilot-agents";
    private static final Instant T0 = Instant.parse("2026-12-14T12:00:00Z");

    private final ObjectMapper mapper = new ObjectMapper();
    private final AtomicInteger reviews = new AtomicInteger();
    private Instant now = T0;
    private final Clock clock = new Clock() {
        @Override
        public java.time.ZoneId getZone() {
            return ZoneOffset.UTC;
        }

        @Override
        public Clock withZone(java.time.ZoneId zone) {
            return this;
        }

        @Override
        public Instant instant() {
            return now;
        }
    };

    private TokenReviewVerifier verifier(TokenReviewer reviewer) {
        return new TokenReviewVerifier(reviewer, AUDIENCE, mapper, clock, Duration.ofSeconds(60));
    }

    private TokenReviewer answering(TokenReviewer.Review review) {
        return (token, audience) -> {
            reviews.incrementAndGet();
            assertEquals(AUDIENCE, audience, "the review asks for this gateway's audience");
            return review;
        };
    }

    private static TokenReviewer.Review accepted(String user) {
        return new TokenReviewer.Review(true, user, List.of(AUDIENCE));
    }

    private String jwt(Instant expiry) throws Exception {
        String claims = mapper.writeValueAsString(java.util.Map.of("exp", expiry.getEpochSecond()));
        return "h." + Base64.getUrlEncoder().withoutPadding().encodeToString(claims.getBytes(StandardCharsets.UTF_8)) + ".s";
    }

    @Test
    void aTokenTheApiServerAcceptsNamesItsServiceAccount() throws Exception {
        var who = verifier(answering(accepted(USER))).verify(jwt(T0.plusSeconds(3600)));
        assertEquals(new WorkloadVerifier.Identity("ns", "pilot-agents"), who);
    }

    @Test
    void aTokenForAnotherAudienceIs401() throws Exception {
        for (var review : List.of(new TokenReviewer.Review(false, "", List.of()),
                new TokenReviewer.Review(true, USER, List.of("https://kubernetes.default.svc")),
                new TokenReviewer.Review(true, USER, List.of()))) {
            Refusal refusal = assertThrows(Refusal.class, () -> verifier(answering(review)).verify(jwt(T0.plusSeconds(60))));
            assertEquals(401, refusal.status());
            assertEquals(true, refusal.getMessage().contains(AUDIENCE), refusal.getMessage());
        }
    }

    @Test
    void aSubjectThatIsNotAServiceAccountIs401() {
        for (String user : List.of("alice", "system:node:n1", "system:serviceaccount:ns", "system:serviceaccount::sa",
                "system:serviceaccount:ns:sa:extra")) {
            Refusal refusal = assertThrows(Refusal.class, () -> verifier(answering(accepted(user))).verify("t"));
            assertEquals(401, refusal.status(), user);
        }
    }

    @Test
    void aReviewThatCannotBeMadeFailsClosedWith503() {
        TokenReviewer down = (token, audience) -> {
            throw new Refusal(503, "refused: the caller could not be verified, the API server did not answer");
        };
        assertEquals(503, assertThrows(Refusal.class, () -> verifier(down).verify("t")).status());
    }

    @Test
    void aVerifiedTokenIsReviewedOnceUntilItsCeilingThenAgain() throws Exception {
        TokenReviewVerifier verifier = verifier(answering(accepted(USER)));
        String token = jwt(T0.plusSeconds(3600));
        verifier.verify(token);
        verifier.verify(token);
        assertEquals(1, reviews.get());
        now = T0.plusSeconds(61);
        verifier.verify(token);
        assertEquals(2, reviews.get());
    }

    @Test
    void aTokenIsNotRememberedPastItsOwnExpiry() throws Exception {
        TokenReviewVerifier verifier = verifier(answering(accepted(USER)));
        String token = jwt(T0.plusSeconds(10));
        verifier.verify(token);
        now = T0.plusSeconds(11);
        verifier.verify(token);
        assertEquals(2, reviews.get());
    }

    @Test
    void aTokenWithoutAReadableExpiryIsReviewedEveryTime() throws Exception {
        TokenReviewVerifier verifier = verifier(answering(accepted(USER)));
        verifier.verify("opaque");
        verifier.verify("opaque");
        assertEquals(2, reviews.get());
        assertNull(verifier.expiryOf("a.b"));
        assertNull(verifier.expiryOf("h.!!!.s"));
    }

    @Test
    void aRefusedTokenIsNeverRemembered() throws Exception {
        TokenReviewVerifier verifier = verifier(answering(new TokenReviewer.Review(false, "", List.of())));
        String token = jwt(T0.plusSeconds(3600));
        assertThrows(Refusal.class, () -> verifier.verify(token));
        assertThrows(Refusal.class, () -> verifier.verify(token));
        assertEquals(2, reviews.get());
        assertEquals(0, verifier.cached());
    }

    @Test
    void concurrentCallsWithOneTokenAllGetTheSameAnswer() throws Exception {
        TokenReviewVerifier verifier = verifier(answering(accepted(USER)));
        String token = jwt(T0.plusSeconds(3600));
        AtomicInteger wrong = new AtomicInteger();
        List<Thread> threads = new java.util.ArrayList<>();
        for (int i = 0; i < 8; i++) {
            threads.add(Thread.ofPlatform().start(() -> {
                for (int n = 0; n < 200; n++) {
                    try {
                        if (!verifier.verify(token).serviceAccount().equals("pilot-agents")) {
                            wrong.incrementAndGet();
                        }
                    } catch (Refusal e) {
                        wrong.incrementAndGet();
                    }
                }
            }));
        }
        for (Thread thread : threads) {
            thread.join();
        }
        assertEquals(0, wrong.get());
    }

    @Test
    void aFullCacheDropsTheExpiredThenTheOldestAndKeepsTheRest() throws Exception {
        TokenReviewVerifier verifier = new TokenReviewVerifier(answering(accepted(USER)), AUDIENCE, mapper, clock,
            Duration.ofSeconds(600), 3);
        String first = jwt(T0.plusSeconds(100));
        String second = jwt(T0.plusSeconds(200));
        String third = jwt(T0.plusSeconds(300));
        verifier.verify(first);
        verifier.verify(second);
        verifier.verify(third);
        assertEquals(3, verifier.cached());

        verifier.verify(jwt(T0.plusSeconds(400)));
        assertEquals(3, verifier.cached(), "one entry made room, the cache was not cleared");
        int before = reviews.get();
        verifier.verify(second);
        verifier.verify(third);
        assertEquals(before, reviews.get(), "the later-expiring entries are still remembered");
        verifier.verify(first);
        assertEquals(before + 1, reviews.get(), "the one that expires first was the one dropped");

        now = T0.plusSeconds(250);
        verifier.verify(jwt(T0.plusSeconds(500)));
        assertEquals(3, verifier.cached(), "the expired entry made the room, so the two live ones stayed");
        int reviewed = reviews.get();
        verifier.verify(third);
        assertEquals(reviewed, reviews.get());
    }
}
