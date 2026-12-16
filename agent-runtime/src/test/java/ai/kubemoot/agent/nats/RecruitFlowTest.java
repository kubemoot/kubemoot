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
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.when;

/** The coordinator's asking for help: the plan, the hold that ends on state, the brief of a sub-crew, the shared digest. */
class RecruitFlowTest {

    private static final ObjectMapper MAPPER = new ObjectMapper();
    private static final String CATALOG = "{\"templates\":[{\"name\":\"reviewer\",\"description\":\"reads contracts\"}],"
            + "\"definitions\":[{\"name\":\"second-look\",\"description\":\"checks a table's answer\"}]}";
    private static final String SEAT_PLAN = "{\"ask\":true,\"scope\":\"agent\",\"templates\":[\"reviewer\"],\"purpose\":\"read the contract\"}";
    private static final String CREW_PLAN = "Sure: {\"ask\":true,\"scope\":\"crew\",\"definition\":\"second-look\","
            + "\"purpose\":\"check the answer\",\"brief\":\"Is the contract void?\",\"memory\":\"crew-only\"}";
    private static final RecruitFlow.Turn TURN = new RecruitFlow.Turn("t-1", "c-1", "p-ann", "what does clause 4 mean");
    private static final String CONCERN = "concern";

    private static RecruitPolicy policy(String scope) {
        return RecruitPolicy.of(Optional.of("gap"), Optional.of(scope), Optional.of(CONCERN), Optional.of(2));
    }

    private static RecruitRequester requester(RecruitPolicy policy, List<RecruitRequest> sent) {
        var r = mock(RecruitRequester.class);
        when(r.policy()).thenReturn(policy);
        when(r.request(any())).thenAnswer(i -> {
            sent.add(i.getArgument(0));
            return RecruitRequester.Outcome.PUBLISHED;
        });
        return r;
    }

    private static RecruitFlow flow(RecruitPolicy policy, String plan, String catalog, List<RecruitRequest> sent,
                                    List<String> briefed) {
        var planner = new RecruitPlanner(MAPPER, (system, prompt) -> plan);
        return new RecruitFlow(MAPPER, requester(policy, sent), planner, () -> catalog,
                (turn, crew, brief) -> briefed.add(crew + ":" + brief), () -> "req-00000001");
    }

    private static RecruitStatus status(String phase, String crew) {
        var n = MAPPER.createObjectNode();
        n.put("messageType", RecruitStatus.MESSAGE_TYPE);
        n.putObject("metadata").put("requestId", "req-00000001").put("phase", phase).put("crew", crew);
        return RecruitStatus.parse(n).orElseThrow();
    }

    @Test
    void onlyTheArchetypesSignalIsATrigger() {
        var f = flow(policy("agent"), SEAT_PLAN, CATALOG, new ArrayList<>(), new ArrayList<>());
        assertTrue(f.isTrigger(CONCERN));
        assertFalse(f.isTrigger("agree"));
        assertFalse(flow(RecruitPolicy.NEVER, SEAT_PLAN, CATALOG, new ArrayList<>(), new ArrayList<>()).isTrigger(CONCERN));
    }

    @Test
    void aSeatIsAskedForAndTheThreadHoldsUntilTheOperatorSaysReady() {
        var sent = new ArrayList<RecruitRequest>();
        var f = flow(policy("agent"), SEAT_PLAN, CATALOG, sent, new ArrayList<>());
        var hold = new RecruitHold();
        assertTrue(f.onSignal(hold, TURN, CONCERN, "nobody here reads contracts"));
        assertEquals(1, sent.size());
        assertTrue(hold.holding());
        f.onStatus(hold, TURN, status("Seating", ""));
        assertTrue(hold.holding(), "a request on its way holds the thread");
        f.onStatus(hold, TURN, status("Ready", ""));
        assertFalse(hold.holding(), "ready ends the hold: the seat joins from the next round");
    }

    @Test
    void theRequestCarriesTheDigestNeverThePerson() {
        var sent = new ArrayList<RecruitRequest>();
        flow(policy("agent"), SEAT_PLAN, CATALOG, sent, new ArrayList<>()).onSignal(new RecruitHold(), TURN, CONCERN, "x");
        String tree = sent.getFirst().tree().toString();
        assertFalse(tree.contains("p-ann"));
        assertTrue(tree.contains(RecruitRequest.hash("p-ann")));
        assertFalse(tree.contains("clause 4"), "nor the question");
    }

    @Test
    void refusedAndFailedEndTheHoldWithoutHelp() {
        for (String phase : List.of("Refused", "Failed", "Retired")) {
            var f = flow(policy("agent"), SEAT_PLAN, CATALOG, new ArrayList<>(), new ArrayList<>());
            var hold = new RecruitHold();
            f.onSignal(hold, TURN, CONCERN, "x");
            f.onStatus(hold, TURN, status(phase, ""));
            assertFalse(hold.holding(), phase);
        }
    }

    @Test
    void aReadySubcrewIsBriefedOnceWithTheCoordinatorsBrief() {
        var sent = new ArrayList<RecruitRequest>();
        var briefed = new ArrayList<String>();
        var f = flow(policy("both"), CREW_PLAN, CATALOG, sent, briefed);
        var hold = new RecruitHold();
        assertTrue(f.onSignal(hold, TURN, CONCERN, "is the table anchored"));
        assertEquals("crew-only", sent.getFirst().tree().get("memory").asText());
        f.onStatus(hold, TURN, status("Forming", ""));
        assertTrue(briefed.isEmpty(), "not before it is ready");
        f.onStatus(hold, TURN, status("Ready", "second-look-req-0000"));
        f.onStatus(hold, TURN, status("Ready", "second-look-req-0000"));
        assertEquals(List.of("second-look-req-0000:Is the contract void?"), briefed);
    }

    @Test
    void aStatusOfARequestThisThreadDidNotMakeChangesNothing() {
        var briefed = new ArrayList<String>();
        var f = flow(policy("both"), CREW_PLAN, CATALOG, new ArrayList<>(), briefed);
        f.onStatus(new RecruitHold(), TURN, status("Ready", "x"));
        assertTrue(briefed.isEmpty());
    }

    @Test
    void noAnswerThePlannerCannotUseAsksNothing() {
        for (String plan : List.of("{\"ask\":false}", "no", "{\"ask\":true,\"scope\":\"agent\",\"templates\":[\"invented\"],\"purpose\":\"p\"}",
                "{\"ask\":true,\"scope\":\"crew\",\"definition\":\"second-look\",\"purpose\":\"p\"}",
                "{\"ask\":true,\"scope\":\"agent\",\"templates\":[\"reviewer\"],\"purpose\":\"\"}")) {
            var sent = new ArrayList<RecruitRequest>();
            assertFalse(flow(policy("both"), plan, CATALOG, sent, new ArrayList<>()).onSignal(new RecruitHold(), TURN, CONCERN, "x"), plan);
            assertTrue(sent.isEmpty());
        }
    }

    @Test
    void theArchetypesScopeLimitsWhatIsAsked() {
        var sent = new ArrayList<RecruitRequest>();
        assertFalse(flow(policy("agent"), CREW_PLAN, CATALOG, sent, new ArrayList<>()).onSignal(new RecruitHold(), TURN, CONCERN, "x"));
        assertFalse(flow(policy("crew"), SEAT_PLAN, CATALOG, sent, new ArrayList<>()).onSignal(new RecruitHold(), TURN, CONCERN, "x"));
        assertTrue(sent.isEmpty());
    }

    @Test
    void anEmptyOrUnreadableCatalogAsksNothing() {
        for (String catalog : List.of("", "not json", "{}")) {
            assertFalse(flow(policy("both"), SEAT_PLAN, catalog, new ArrayList<>(), new ArrayList<>())
                    .onSignal(new RecruitHold(), TURN, CONCERN, "x"), catalog);
        }
    }

    @Test
    void aFailingModelAsksNothing() {
        var planner = new RecruitPlanner(MAPPER, (s, p) -> { throw new IllegalStateException("down"); });
        var f = new RecruitFlow(MAPPER, requester(policy("both"), new ArrayList<>()), planner, () -> CATALOG,
                (t, c, b) -> { }, () -> "req-00000001");
        assertFalse(f.onSignal(new RecruitHold(), TURN, CONCERN, "x"));
    }

    @Test
    void theHoldHasNoTimerAndIgnoresBlankIds() {
        var hold = new RecruitHold();
        hold.begin(" ");
        hold.begin(null);
        assertFalse(hold.holding());
        hold.begin("r");
        for (String phase : List.of("Pending", "NeedsApproval", "Approved", "Seating", "Forming", "Waking")) {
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

    @Test
    void theCatalogParsesNamesAndSkipsBlankOnes() {
        var c = RecruitCatalog.parse(MAPPER, "{\"templates\":[{\"name\":\"a\"},{\"name\":\"\"}],\"definitions\":[]}");
        assertEquals(1, c.templates().size());
        assertTrue(c.hasTemplate("a"));
        assertFalse(c.hasDefinition("a"));
    }
}
