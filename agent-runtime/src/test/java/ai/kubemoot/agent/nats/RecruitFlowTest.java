package ai.kubemoot.agent.nats;

import com.fasterxml.jackson.databind.ObjectMapper;
import org.junit.jupiter.api.Test;

import java.nio.file.Files;
import java.nio.file.Path;
import java.util.ArrayList;
import java.util.List;
import java.util.Optional;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

/** The coordinator's asking for help: the hold that ends on state, the brief of a sub-crew, the shared digest. */
class RecruitFlowTest {

    private static final ObjectMapper MAPPER = new ObjectMapper();
    private static final RecruitFlow.Turn TURN = new RecruitFlow.Turn("t-1", "c-1", "p-ann", "what does clause 4 mean");

    private static RecruitPolicy policy(String scope) {
        return RecruitPolicy.of(Optional.of("gap"), Optional.of(scope), Optional.of("concern"), Optional.of(2));
    }

    private static RecruitFlow flow(List<String> briefed) {
        return new RecruitFlow((turn, crew, brief) -> briefed.add(crew + ":" + brief));
    }

    private static RecruitStatus status(String phase, String crew) {
        var n = MAPPER.createObjectNode();
        n.put("messageType", RecruitStatus.MESSAGE_TYPE);
        n.putObject("metadata").put("requestId", "req-00000001").put("phase", phase).put("crew", crew);
        return RecruitStatus.parse(n).orElseThrow();
    }

    @Test
    void aSeatHoldsTheThreadUntilTheOperatorSaysReady() {
        var f = flow(new ArrayList<>());
        var hold = new RecruitHold();
        f.expect(hold, "req-00000001", null);
        assertTrue(hold.holding());
        f.onStatus(hold, TURN, status("Seating", ""));
        assertTrue(hold.holding(), "a request on its way holds the thread");
        f.onStatus(hold, TURN, status("Ready", ""));
        assertFalse(hold.holding(), "ready ends the hold: the seat joins from the next round");
    }

    @Test
    void refusedAndFailedEndTheHoldWithoutHelp() {
        for (String phase : List.of("Refused", "Failed", "Retired")) {
            var f = flow(new ArrayList<>());
            var hold = new RecruitHold();
            f.expect(hold, "req-00000001", "a brief");
            f.onStatus(hold, TURN, status(phase, ""));
            assertFalse(hold.holding(), phase);
        }
    }

    @Test
    void aReadySubcrewIsBriefedOnceWithTheCoordinatorsBrief() {
        var briefed = new ArrayList<String>();
        var f = flow(briefed);
        var hold = new RecruitHold();
        f.expect(hold, "req-00000001", "Is the contract void?");
        f.onStatus(hold, TURN, status("Forming", ""));
        assertTrue(briefed.isEmpty(), "not before it is ready");
        f.onStatus(hold, TURN, status("Ready", "second-look-req-0000"));
        f.onStatus(hold, TURN, status("Ready", "second-look-req-0000"));
        assertEquals(List.of("second-look-req-0000:Is the contract void?"), briefed);
    }

    @Test
    void aStatusOfARequestThisThreadDidNotMakeChangesNothing() {
        var briefed = new ArrayList<String>();
        flow(briefed).onStatus(new RecruitHold(), TURN, status("Ready", "x"));
        assertTrue(briefed.isEmpty());
    }

    @Test
    void theHoldHasNoTimerAndIgnoresBlankIds() {
        var hold = new RecruitHold();
        hold.begin(" ");
        hold.begin(null);
        assertFalse(hold.holding());
        hold.begin("r");
        for (String phase : List.of("Pending", "NeedsApproval", "Approved", "Seating", "Forming")) {
            hold.apply("r", phase);
            assertTrue(hold.holding(), phase);
        }
        hold.apply("r", "Ready");
        assertFalse(hold.holding());
    }

    /** The door and the runtime hash a person the same way: both read the one set of vectors. */
    @Test
    void theRequesterDigestMatchesTheSharedVectors() throws Exception {
        var vectors = MAPPER.readTree(Files.readString(Path.of("..", "operator/pkg/bus/vectors/requester-digest.json")));
        assertTrue(vectors.path("vectors").size() >= 3);
        vectors.path("vectors").forEach(v ->
                assertEquals(v.get("digest").asText(), RecruitRequest.hash(v.get("personId").asText()), v.get("personId").asText()));
    }

    @Test
    void policyBothAllowsEitherKindAndOneScopeAllowsItsOwn() {
        var both = policy("both");
        assertTrue(both.allows(RecruitPolicy.Scope.AGENT) && both.allows(RecruitPolicy.Scope.CREW));
        assertTrue(policy("crew").allows(RecruitPolicy.Scope.CREW));
        assertFalse(policy("crew").allows(RecruitPolicy.Scope.AGENT));
        assertTrue(policy("agent").allows(RecruitPolicy.Scope.AGENT));
        assertFalse(policy("agent").allows(RecruitPolicy.Scope.CREW));
    }
}
