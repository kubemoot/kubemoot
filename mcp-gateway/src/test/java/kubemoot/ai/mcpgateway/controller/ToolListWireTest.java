package kubemoot.ai.mcpgateway.controller;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import kubemoot.ai.mcpgateway.controller.ToolController.ToolListResponse;
import kubemoot.ai.mcpgateway.model.ToolInfo;
import org.junit.jupiter.api.Test;

import java.util.List;
import java.util.Map;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;

/** The fields the agent runtime reads from a tool list: the server's name and whether the tool is listed per person. */
class ToolListWireTest {

    private final ObjectMapper mapper = new ObjectMapper();

    @Test
    void aPerPersonToolIsMarkedAndAnotherToolIsNotMarkedAtAll() throws Exception {
        var perPerson = new ToolInfo("search", "s", Map.of("type", "object"), "id-1", "oreilly").asPerPerson();
        var plain = new ToolInfo("get_pods", "p", Map.of("type", "object"), "id-2", "cluster");

        JsonNode json = mapper.readTree(mapper.writeValueAsString(new ToolListResponse(2, List.of(perPerson, plain))));

        assertEquals("oreilly", json.path("tools").get(0).path("serverName").asText());
        assertTrue(json.path("tools").get(0).path("perPerson").asBoolean());
        assertEquals("cluster", json.path("tools").get(1).path("serverName").asText());
        assertTrue(json.path("tools").get(1).path("perPerson").isMissingNode(), "a tool listed for everyone carries no flag");
    }
}
