package ai.kubemoot.agent.nats;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import org.junit.jupiter.api.Test;

import java.util.List;
import java.util.Set;

import static org.junit.jupiter.api.Assertions.assertEquals;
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
        return DiscussionOrchestrator.namedDomains(type, new ObjectMapper().readTree(metadata), answering);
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
}
