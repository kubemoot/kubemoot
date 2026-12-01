package kubemoot.ai.mcpgateway.model;

import com.fasterxml.jackson.databind.ObjectMapper;
import kubemoot.ai.mcpgateway.model.CallerCredentialConfig.Mode;
import org.junit.jupiter.api.Test;

import java.util.List;
import java.util.Set;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;

class ToolRequirementTest {

    @Test
    void aRequirementIsMetOnlyByAPersonWhoWasGrantedEveryScope() {
        var requirement = new ToolRequirement("ask", List.of("expert", "read"));

        assertTrue(requirement.metBy(Set.of("openid", "expert", "read")));
        assertFalse(requirement.metBy(Set.of("expert")));
        assertFalse(requirement.metBy(Set.of()));
        assertFalse(requirement.metBy(null));
    }

    @Test
    void aRequirementNeedsAToolAndAScope() {
        assertThrows(IllegalArgumentException.class, () -> new ToolRequirement(" ", List.of("a")));
        assertThrows(IllegalArgumentException.class, () -> new ToolRequirement("t", List.of()));
        assertThrows(IllegalArgumentException.class, () -> new ToolRequirement("t", null));
        assertThrows(IllegalArgumentException.class, () -> new ToolRequirement("t", List.of(" ")));
    }

    @Test
    void requirementsAreReadFromTheRegistrationAndNeedModeRequiredWithAnAccount() throws Exception {
        var mapper = new ObjectMapper();
        var config = mapper.readValue("""
            {"mode":"Required","account":"library","toolRequirements":[{"tool":"ask","scopes":["expert"]}]}""",
            CallerCredentialConfig.class);

        assertEquals(List.of(new ToolRequirement("ask", List.of("expert"))), config.toolRequirements());
        var verifierServer = assertThrows(Exception.class, () -> mapper.readValue("""
            {"mode":"Required","verifier":"oreilly","toolRequirements":[{"tool":"ask","scopes":["expert"]}]}""",
            CallerCredentialConfig.class));
        assertTrue(String.valueOf(verifierServer.getMessage()).contains("toolRequirements"));
        assertThrows(IllegalArgumentException.class, () -> new CallerCredentialConfig(Mode.OFF, null, null, null,
            List.of(), false, null, List.of(new ToolRequirement("ask", List.of("expert")))));
    }

    @Test
    void aRegistrationWithoutRequirementsHasNone() throws Exception {
        var config = new ObjectMapper().readValue("{\"mode\":\"Required\",\"verifier\":\"oreilly\"}",
            CallerCredentialConfig.class);

        assertEquals(List.of(), config.toolRequirements());
    }
}
