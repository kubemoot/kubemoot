package ai.kubemoot.agent.nats;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import org.junit.jupiter.api.Test;

import java.util.List;
import java.util.Set;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

class ReengagementTest {

    private static final String RESUMES = """
            [{"name":"k8s-metrics","domains":["kubernetes","metrics","GPU utilization"]},
             {"name":"proxmox-pve","domains":["Proxmox VE","PCIe passthrough","virtual machines"]},
             {"name":"nas","domains":["TrueNAS","storage"]},
             {"name":"generalist"}]""";

    private static JsonNode resumes() throws Exception {
        return new ObjectMapper().readTree(RESUMES);
    }

    private static final Set<String> CREW = Set.of("k8s-metrics", "proxmox-pve", "nas", "generalist");

    @Test
    void theOwnerOfANamedDomainIsFound() throws Exception {
        assertEquals(List.of("proxmox-pve"), Reengagement.owners(resumes(), List.of("proxmox"), CREW));
        assertEquals(List.of("proxmox-pve"), Reengagement.owners(resumes(), List.of("PCIe passthrough"), CREW));
    }

    @Test
    void theBestMatchComesFirstThenByName() throws Exception {
        var owners = Reengagement.owners(resumes(), List.of("GPU utilization", "storage", "metrics"), CREW);
        assertEquals(List.of("k8s-metrics", "nas"), owners, "three shared terms before one");
    }

    @Test
    void noNamedDomainReengagesNobody() throws Exception {
        assertTrue(Reengagement.owners(resumes(), List.of(), CREW).isEmpty());
        assertTrue(Reengagement.owners(resumes(), null, CREW).isEmpty());
    }

    @Test
    void aDomainNobodyDeclaresAndAnAgentWithoutDomainsReengageNobody() throws Exception {
        assertTrue(Reengagement.owners(resumes(), List.of("cryptography"), CREW).isEmpty());
        assertTrue(Reengagement.owners(resumes(), List.of("generalist"), CREW).isEmpty(),
                "a name is not a domain; an agent that declares none owns none");
    }

    @Test
    void onlyTheCandidatesAreConsidered() throws Exception {
        assertTrue(Reengagement.owners(resumes(), List.of("proxmox"), Set.of("nas")).isEmpty());
        assertTrue(Reengagement.owners(null, List.of("proxmox"), CREW).isEmpty(), "unreadable resumes");
    }

    private static List<String> named(String type, String metadata, boolean answering) throws Exception {
        // A concern wakes an owner only when it names a claim and the evidence against it; these tests are about the domains.
        String withClaim = metadata.startsWith("{\"metadata\":{")
                ? metadata.replaceFirst("\\{\"metadata\":\\{", "{\"metadata\":{\"signalDoubted\":\"c\",\"signalContradiction\":\"e\",")
                : metadata;
        return DiscussionOrchestrator.namedDomains(type, new ObjectMapper().readTree(withClaim), answering);
    }

    private static List<String> namedBare(String type, String metadata) throws Exception {
        return DiscussionOrchestrator.namedDomains(type, new ObjectMapper().readTree(metadata), false);
    }

    @Test
    void namedDomainsReadsOnlyAWellFormedListOnAConcernOrQuestion() throws Exception {
        assertEquals(List.of("proxmox", "pve"), named("concern",
                "{\"metadata\":{\"signalDomains\":[\"proxmox\",\" pve \"]}}", false));
        assertEquals(List.of("proxmox"), named("question", "{\"metadata\":{\"signalDomains\":[\"proxmox\"]}}", false));
        assertEquals(List.of(), named("agree", "{\"metadata\":{\"signalDomains\":[\"proxmox\"]}}", false));
        assertEquals(List.of(), named("concern", "{\"metadata\":{\"signalDomains\":[\"proxmox\"]}}", true),
                "an answer names nobody");
    }

    @Test
    void aConcernWithoutAClaimAndItsEvidenceNamesNoDomainsToWake() throws Exception {
        String domains = "\"signalDomains\":[\"proxmox\"]";
        assertEquals(List.of(), namedBare("concern", "{\"metadata\":{" + domains + "}}"), "neither");
        assertEquals(List.of(), namedBare("concern", "{\"metadata\":{" + domains + ",\"signalDoubted\":\"7 nodes\"}}"),
                "a claim with no evidence");
        assertEquals(List.of(), namedBare("concern", "{\"metadata\":{" + domains + ",\"signalContradiction\":\"k1\"}}"),
                "evidence with no claim");
        assertEquals(List.of(), namedBare("concern", "{\"metadata\":{" + domains + ",\"signalDoubted\":\"  \","
                + "\"signalContradiction\":\"k1\"}}"), "a blank claim");
        assertEquals(List.of(), namedBare("question", "{\"metadata\":{\"signalKind\":\"concern\"," + domains + "}}"),
                "a concern published as a question is gated the same way");
        assertEquals(List.of("proxmox"), namedBare("concern", "{\"metadata\":{" + domains
                + ",\"signalDoubted\":\"the 5090 is unbound\",\"signalContradiction\":\"k1: bound\"}}"), "both named");
        assertEquals(List.of("proxmox"), namedBare("question", "{\"metadata\":{" + domains + "}}"),
                "a plain question is not a concern and needs no claim");
    }

    @Test
    void namedDomainsSurvivesUnexpectedInput() throws Exception {
        assertEquals(List.of(), DiscussionOrchestrator.namedDomains("concern", null, false), "no message");
        assertEquals(List.of(), named("concern", "{\"metadata\":{\"signalDomains\":\"proxmox\"}}", false), "a string");
        assertEquals(List.of(), named("concern", "{\"metadata\":{\"signalDomains\":{\"a\":1}}}", false), "an object");
        assertEquals(List.of(), named("concern", "{\"metadata\":{\"signalDomains\":null}}", false), "null");
        assertEquals(List.of(), named("concern", "{}", false), "no metadata");
        assertEquals(List.of(), named("concern", "{\"metadata\":\"x\"}", false), "metadata that is no object");
        assertEquals(List.of(), named("concern",
                "{\"metadata\":{\"signalDomains\":[\"\",\"  \",null,{\"a\":1},[1]]}}", false),
                "blank and non-text entries name nothing");
        assertEquals(List.of("7"), named("concern", "{\"metadata\":{\"signalDomains\":[7]}}", false),
                "a number reads as its text and matches no owner");
    }

    @Test
    void ownersIgnoresBlankAndNonMatchingNames() throws Exception {
        assertTrue(Reengagement.owners(resumes(), List.of("", "  ", "7"), CREW).isEmpty());
    }

    @Test
    void aRoundChangedTheFindingOnlyWhenTheVerdictMovedOrAnOwnerObjectedDifferently() {
        assertTrue(DiscussionOrchestrator.changedFinding(false, "agree", "concern"), "a recheck that moved agree to concern");
        assertTrue(DiscussionOrchestrator.changedFinding(false, "concern", "agree"), "and concern to agree");
        assertFalse(DiscussionOrchestrator.changedFinding(false, "agree", "agree"), "a recheck that agreed again");
        assertFalse(DiscussionOrchestrator.changedFinding(false, "", "agree"), "no earlier verdict to change");
        assertFalse(DiscussionOrchestrator.changedFinding(false, "agree", "failure"), "a failure changes nothing");
        assertTrue(DiscussionOrchestrator.changedFinding(true, "", "concern"), "a re-convened agent that objected");
        assertTrue(DiscussionOrchestrator.changedFinding(true, "stand_aside", "block"));
        assertTrue(DiscussionOrchestrator.changedFinding(true, "concern", "block"), "a different objection");
        assertFalse(DiscussionOrchestrator.changedFinding(true, "concern", "concern"), "the same concern repeated");
        assertFalse(DiscussionOrchestrator.changedFinding(true, "stand_aside", "agree"));
        assertFalse(DiscussionOrchestrator.changedFinding(true, "stand_aside", "stand_aside"));
        assertFalse(DiscussionOrchestrator.changedFinding(true, "", "failure"), "a failed agent is a failure");
    }

    @Test
    void aDeclaredKindThatRepeatsIsComparedByItsOwnNameAndIsNotChanged() throws Exception {
        var state = new DiscussionOrchestrator.ThreadState("t-declared");
        state.declaredSignals.put("a", "vote_yes: the count holds");
        var again = new ObjectMapper().readTree("{\"metadata\":{\"signalKind\":\"vote_yes\"}}");
        var other = new ObjectMapper().readTree("{\"metadata\":{\"signalKind\":\"vote_no\"}}");

        String earlier = DiscussionOrchestrator.earlierVerdict(state, "a");

        assertEquals("vote_yes", earlier);
        assertEquals("vote_yes", DiscussionOrchestrator.verdictKind("signal", again));
        assertFalse(DiscussionOrchestrator.changedFinding(false, earlier, DiscussionOrchestrator.verdictKind("signal", again)),
                "the same declared kind again changed nothing");
        assertTrue(DiscussionOrchestrator.changedFinding(false, earlier, DiscussionOrchestrator.verdictKind("signal", other)),
                "another declared kind did");
        assertEquals("agree", DiscussionOrchestrator.verdictKind("agree", again), "a built-in signal is its own kind");
        assertEquals("signal", DiscussionOrchestrator.verdictKind("signal", null), "no message, no kind to read");
    }
}
