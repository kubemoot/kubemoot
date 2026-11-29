package ai.kubemoot.agent.mcp;

import ai.kubemoot.agent.gateway.GatewayClient;
import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import org.junit.jupiter.api.Test;

import java.io.IOException;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.ArrayList;
import java.util.List;
import java.util.Map;
import java.util.TreeMap;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;

/** The collision and prefix rule, against the fixture the Go sidecar, the operator and the gateway read too. */
class ToolScopeFixtureTest {

    private static List<String> strings(JsonNode array) {
        var out = new ArrayList<String>();
        array.forEach(n -> out.add(n.asText()));
        return out;
    }

    @Test
    void everyCaseOfTheSharedFixtureHolds() throws IOException {
        JsonNode doc = new ObjectMapper().readTree(Files.readString(Path.of("..", "testdata", "tool-scope.json")));
        assertFalse(doc.path("cases").isEmpty());
        for (JsonNode c : doc.path("cases")) {
            var listed = new ArrayList<GatewayClient.ToolInfo>();
            c.path("listed").forEach(t -> listed.add(
                    new GatewayClient.ToolInfo(t.path("tool").asText(), "", null, t.path("server").asText())));
            var catalog = ToolCatalog.build(listed, strings(c.path("enabled")), strings(c.path("disabled")));
            String name = c.path("name").asText();

            var exposed = new TreeMap<String, String>();
            catalog.exposed().forEach((model, e) -> exposed.put(model, e.ref().qualified()));
            assertEquals(map(c.path("exposed")), exposed, name);

            var ambiguous = new TreeMap<String, List<String>>();
            catalog.ambiguous().forEach(ambiguous::put);
            var want = new TreeMap<String, List<String>>();
            c.path("ambiguous").fields().forEachRemaining(f -> want.put(f.getKey(), strings(f.getValue())));
            assertEquals(want, ambiguous, name);
        }
    }

    private static Map<String, String> map(JsonNode object) {
        var out = new TreeMap<String, String>();
        object.fields().forEachRemaining(f -> out.put(f.getKey(), f.getValue().asText()));
        return out;
    }
}
