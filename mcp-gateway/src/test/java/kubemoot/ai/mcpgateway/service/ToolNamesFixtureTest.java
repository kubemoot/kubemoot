package kubemoot.ai.mcpgateway.service;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import kubemoot.ai.mcpgateway.model.ToolInfo;
import org.junit.jupiter.api.Test;

import java.io.IOException;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.ArrayList;
import java.util.Map;
import java.util.TreeMap;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;

/** The names the MCP endpoint lists, against the fixture the runtime, the sidecar and the operator read too. */
class ToolNamesFixtureTest {

    @Test
    void theEndpointListsEachCasesToolsUnderTheFixturesNames() throws IOException {
        JsonNode doc = new ObjectMapper().readTree(Files.readString(Path.of("..", "testdata", "tool-scope.json")));
        assertFalse(doc.path("cases").isEmpty());
        for (JsonNode c : doc.path("cases")) {
            var listed = new ArrayList<ToolInfo>();
            c.path("listed").forEach(t -> listed.add(new ToolInfo(t.path("tool").asText(), "", Map.of(),
                t.path("server").asText() + "-id", t.path("server").asText())));
            Map<String, String> got = new TreeMap<>();
            ToolNames.exposed(listed).forEach(t -> got.put(t.name(), t.serverName()));
            Map<String, String> want = new TreeMap<>();
            c.path("all").fields().forEachRemaining(f -> want.put(f.getKey(), f.getValue().asText().split("/")[0]));
            assertEquals(want, got, c.path("name").asText());
        }
    }

    @Test
    void theGatewaysOwnToolsAreNamedAsTheFixtureTheOperatorAllowsThem() throws IOException {
        JsonNode doc = new ObjectMapper().readTree(Files.readString(Path.of("..", "testdata", "tool-scope.json")));
        var want = new ArrayList<String>();
        doc.path("metaTools").forEach(n -> want.add(n.asText()));
        var service = new MetaToolsService(null, null, new kubemoot.ai.mcpgateway.config.McpGatewayProperties(),
            new ObjectMapper(), org.springframework.web.reactive.function.client.WebClient.builder());
        var got = new ArrayList<String>();
        service.getMetaTools().forEach(t -> got.add(t.name()));
        assertEquals(want, got);
        want.forEach(name -> org.junit.jupiter.api.Assertions.assertTrue(service.isMetaTool(name), name));
    }
}
