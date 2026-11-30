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
}
