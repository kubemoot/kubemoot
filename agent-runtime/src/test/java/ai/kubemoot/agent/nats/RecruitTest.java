package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.config.AgentProperties;
import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import io.nats.client.Connection;
import org.junit.jupiter.api.Test;
import org.mockito.Answers;

import java.util.List;
import java.util.Optional;
import java.util.Set;
import java.util.TreeSet;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.ArgumentMatchers.eq;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.never;
import static org.mockito.Mockito.times;
import static org.mockito.Mockito.verify;
import static org.mockito.Mockito.when;

/** The coordinator's side of a request for help: reading the archetype's block, the request, and its status. */
class RecruitTest {

    private static final ObjectMapper MAPPER = new ObjectMapper();
    private static final String SUBJECT = "kubemoot.recruit.team.alpha.q";
    private static final String THREAD = "thread-1";
    private static final String REQ = "req-00000001";
    private static final String PURPOSE = "a second look";
    private static final String WHEN_GAP = "gap";

    private static String digest() {
        return RecruitRequest.hash("alice");
    }

    private static RecruitRequest seat(String threadId, String purpose) {
        return RecruitRequest.of(MAPPER, REQ, threadId, Optional.of("conv-1"), RecruitPolicy.Scope.AGENT,
                List.of("reviewer"), Optional.empty(), purpose, digest(), false);
    }

    @Test
    void policyAbsentOrUnknownMeansNever() {
        assertFalse(RecruitPolicy.of(Optional.empty(), Optional.empty(), Optional.empty(), Optional.empty()).mayAsk());
        assertFalse(RecruitPolicy.of(Optional.of("sometimes"), Optional.of("crew"), Optional.empty(), Optional.of(3)).mayAsk());
        assertFalse(RecruitPolicy.of(Optional.of("never"), Optional.of("agent"), Optional.empty(), Optional.of(3)).mayAsk());
    }

    @Test
    void policyGapReadsScopeSignalAndAllowance() {
        var p = RecruitPolicy.of(Optional.of(" GAP "), Optional.of("crew"), Optional.of("concern"), Optional.of(2));
        assertTrue(p.mayAsk());
        assertEquals(RecruitPolicy.Scope.CREW, p.scope());
        assertEquals("concern", p.signal());
        assertEquals(2, p.maxPerDiscussion());
        var dflt = RecruitPolicy.of(Optional.of(WHEN_GAP), Optional.of("bogus"), Optional.empty(), Optional.empty());
        assertEquals(RecruitPolicy.Scope.AGENT, dflt.scope());
        assertEquals(RecruitPolicy.DEFAULT_MAX_PER_DISCUSSION, dflt.maxPerDiscussion());
    }

    @Test
    void policyClampsTheAllowanceAndZeroAsksNothing() {
        assertEquals(RecruitPolicy.MAX_ALLOWED,
                RecruitPolicy.of(Optional.of(WHEN_GAP), Optional.empty(), Optional.empty(), Optional.of(99)).maxPerDiscussion());
        assertFalse(RecruitPolicy.of(Optional.of(WHEN_GAP), Optional.empty(), Optional.empty(), Optional.of(0)).mayAsk());
        assertFalse(RecruitPolicy.of(Optional.of(WHEN_GAP), Optional.empty(), Optional.empty(), Optional.of(-3)).mayAsk());
    }

    /** The request has the fields of the schema and no others: nothing of the question, the brief or the person. */
    @Test
    void requestCarriesOnlyTheSchemaFields() {
        Set<String> keys = new TreeSet<>();
        seat(THREAD, PURPOSE).tree().fieldNames().forEachRemaining(keys::add);
        assertEquals(new TreeSet<>(Set.of("requestId", "threadId", "conversationId", "scope", "templates", "purpose", "requesterHash")), keys);
        assertFalse(seat(THREAD, PURPOSE).tree().toString().contains("alice"), "the person never travels, only the digest");
    }

    @Test
    void subcrewRequestNamesDefinitionAndMemory() {
        var r = RecruitRequest.of(MAPPER, REQ, THREAD, Optional.empty(), RecruitPolicy.Scope.CREW, List.of(),
                Optional.of("scribe"), PURPOSE, digest(), true).tree();
        assertEquals("scribe", r.get("definition").asText());
        assertEquals("crew-only", r.get("memory").asText());
        assertFalse(r.has("templates"));
        assertFalse(r.has("conversationId"));
    }

    @Test
    void requestRefusesWhatBreaksTheContract() {
        assertThrows(IllegalArgumentException.class, () -> seat(THREAD, " "));
        assertThrows(IllegalArgumentException.class, () -> seat(THREAD, "x".repeat(513)));
        assertEquals(512, seat(THREAD, "x".repeat(512)).tree().get("purpose").asText().length());
        assertThrows(IllegalArgumentException.class, () -> RecruitRequest.of(MAPPER, REQ, THREAD, Optional.empty(),
                RecruitPolicy.Scope.AGENT, List.of(), Optional.empty(), PURPOSE, digest(), false));
        assertThrows(IllegalArgumentException.class, () -> RecruitRequest.of(MAPPER, REQ, THREAD, Optional.empty(),
                RecruitPolicy.Scope.AGENT, List.of("a", "b", "c", "d", "e"), Optional.empty(), PURPOSE, digest(), false));
        assertThrows(IllegalArgumentException.class, () -> RecruitRequest.of(MAPPER, REQ, THREAD, Optional.empty(),
                RecruitPolicy.Scope.CREW, List.of(), Optional.empty(), PURPOSE, digest(), false));
        assertThrows(IllegalArgumentException.class, () -> RecruitRequest.of(MAPPER, REQ, THREAD, Optional.empty(),
                RecruitPolicy.Scope.AGENT, List.of("a"), Optional.empty(), PURPOSE, "alice@example.org", false));
    }

    private static RecruitRequester requester(NatsConnectionProvider provider, Optional<String> when, Optional<Integer> max) {
        var props = mock(AgentProperties.class, Answers.RETURNS_DEEP_STUBS);
        when(props.discuss().recruitWhen()).thenReturn(when);
        when(props.discuss().recruitScope()).thenReturn(Optional.empty());
        when(props.discuss().recruitSignal()).thenReturn(Optional.empty());
        when(props.discuss().recruitMaxPerDiscussion()).thenReturn(max);
        return new RecruitRequester(provider, props, MAPPER);
    }

    private static NatsConnectionProvider provider(Connection conn) {
        var provider = mock(NatsConnectionProvider.class);
        var scope = mock(CrewScope.class);
        when(scope.recruitSubject()).thenReturn(SUBJECT);
        when(provider.scope()).thenReturn(scope);
        when(provider.getConnection()).thenReturn(conn);
        return provider;
    }

    @Test
    void requesterPublishesOncePerAllowanceAndNeverWhenTheArchetypeSaysNever() {
        var conn = mock(Connection.class);
        var never = requester(provider(conn), Optional.empty(), Optional.empty());
        assertEquals(RecruitRequester.Outcome.NOT_ALLOWED, never.request(seat(THREAD, PURPOSE)));
        verify(conn, never()).publish(any(String.class), any(byte[].class));

        var asks = requester(provider(conn), Optional.of(WHEN_GAP), Optional.of(1));
        assertEquals(RecruitRequester.Outcome.PUBLISHED, asks.request(seat(THREAD, PURPOSE)));
        assertEquals(RecruitRequester.Outcome.OVER_LIMIT, asks.request(seat(THREAD, PURPOSE)), "the allowance of the thread is used");
        assertEquals(RecruitRequester.Outcome.PUBLISHED, asks.request(seat("thread-2", PURPOSE)), "another thread has its own");
        asks.forget(THREAD);
        assertEquals(RecruitRequester.Outcome.PUBLISHED, asks.request(seat(THREAD, PURPOSE)));
        verify(conn, times(3)).publish(eq(SUBJECT), any(byte[].class));
    }

    @Test
    void requesterWithNoBusAsksNothing() {
        var asks = requester(provider(null), Optional.of(WHEN_GAP), Optional.empty());
        assertEquals(RecruitRequester.Outcome.NO_BUS, asks.request(seat(THREAD, PURPOSE)));
    }

    private static byte[] status(String phase, String reason) throws Exception {
        var n = MAPPER.createObjectNode();
        n.put("messageType", RecruitStatus.MESSAGE_TYPE);
        var meta = n.putObject("metadata");
        meta.put("requestId", REQ).put("threadId", THREAD).put("phase", phase).put("reason", reason);
        meta.putArray("agents").add("reviewer-req-0000");
        return MAPPER.writeValueAsBytes(n);
    }

    @Test
    void statusReadsReadyAndEndedWithoutHelp() throws Exception {
        var ready = RecruitStatus.parse(MAPPER, status("Ready", "")).orElseThrow();
        assertTrue(ready.isReady());
        assertFalse(ready.endedWithoutHelp());
        assertEquals(List.of("reviewer-req-0000"), ready.agents());
        for (String phase : List.of("Refused", "Failed", "Retired")) {
            assertTrue(RecruitStatus.parse(MAPPER, status(phase, "ThreadSettled")).orElseThrow().endedWithoutHelp(), phase);
        }
        assertFalse(RecruitStatus.parse(MAPPER, status("Promoted", "")).orElseThrow().endedWithoutHelp());
        assertFalse(RecruitStatus.parse(MAPPER, status("Seating", "")).orElseThrow().isReady());
    }

    @Test
    void statusIgnoresWhatIsNotAStatus() throws Exception {
        assertTrue(RecruitStatus.parse(MAPPER, "not json".getBytes()).isEmpty());
        assertTrue(RecruitStatus.parse(MAPPER, "{\"messageType\":\"ready\"}".getBytes()).isEmpty());
        JsonNode noPhase = MAPPER.readTree("{\"messageType\":\"recruit_status\",\"metadata\":{\"requestId\":\"r\"}}");
        assertTrue(RecruitStatus.parse(MAPPER, MAPPER.writeValueAsBytes(noPhase)).isEmpty());
    }
}
