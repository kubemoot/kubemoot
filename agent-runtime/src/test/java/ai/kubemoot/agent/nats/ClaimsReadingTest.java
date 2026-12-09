package ai.kubemoot.agent.nats;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import io.micrometer.core.instrument.simple.SimpleMeterRegistry;
import org.junit.jupiter.api.Test;

import java.util.concurrent.atomic.AtomicInteger;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertSame;
import static org.junit.jupiter.api.Assertions.assertTrue;

/** The switch: off reads every text as sent and asks nothing; on is the one check, with its sources loaded on the first claim. */
class ClaimsReadingTest {

    private static final ObjectMapper MAPPER = new ObjectMapper();
    private static final SourcedClaims.Sources NOTHING = new SourcedClaims.Sources() {
        @Override public boolean producedKey(String agent, String ref) { return false; }
        @Override public boolean givenLabel(String agent, String ref) { return false; }
    };

    private static JsonNode claimEvidence() throws Exception {
        return MAPPER.readTree("[{\"claim\":\"c\",\"refs\":[\"gpu/001-x\"]}]");
    }

    @Test
    void offReadsEveryTextAsSentAndNeverAsksForSources() throws Exception {
        var off = ClaimsReading.off();
        String text = "finding " + SourcedClaims.OPEN + "[{\"claim\":\"c\"}]" + SourcedClaims.CLOSE;
        assertSame(text, off.of("t1").read("gpu", text, claimEvidence()), "the very same text");
        assertEquals("", off.promptNote(), "no new prompt text");
        assertFalse(off.on());
    }

    @Test
    void theSwitchIsOffWhenTheOperatorSetNothing() {
        assertFalse(ClaimsReading.configured());
        assertFalse(ClaimsReading.fromConfig(null, null, null).on());
    }

    @Test
    void onChecksAndLoadsTheSourcesOnlyWhenAClaimIsMet() throws Exception {
        var loads = new AtomicInteger();
        var on = new ClaimsReading(true, thread -> {
            loads.incrementAndGet();
            return NOTHING;
        }, null);
        var reader = on.of("t1");
        assertEquals("plain", reader.read("gpu", "plain", null));
        assertEquals(0, loads.get(), "a finding with no claim loads nothing");
        String shown = reader.read("gpu", "f", claimEvidence());
        assertTrue(shown.contains("UNSUPPORTED (not found: gpu/001-x): c"), shown);
        reader.read("gpu", "f", claimEvidence());
        assertEquals(1, loads.get(), "loaded once per reader");
        assertTrue(on.promptNote().contains(SourcedClaims.OPEN));
    }

    @Test
    void onCountsWhatItReadsForTheMeasurement() throws Exception {
        var registry = new SimpleMeterRegistry();
        var on = new ClaimsReading(true, thread -> NOTHING, new DiscussionMetrics(registry));
        on.of("t1").read("gpu", "f " + SourcedClaims.OPEN + "nonsense" + SourcedClaims.CLOSE, claimEvidence());
        assertEquals(1.0, registry.get("kubemoot_discussion_claims_total").tag("result", "unsupported").counter().count());
        assertEquals(1.0, registry.get("kubemoot_discussion_claims_total").tag("result", "malformed").counter().count());
        assertTrue(registry.find("kubemoot_discussion_claims_total").tag("result", "supported").counter() == null,
                "a series of a count of zero is not created");
    }

    @Test
    void offCreatesNoSeries() throws Exception {
        var registry = new SimpleMeterRegistry();
        new DiscussionMetrics(registry);
        assertTrue(registry.find("kubemoot_discussion_claims_total").counters().isEmpty());
    }
}
