package kubemoot.ai.mcpgateway.model;

import com.fasterxml.jackson.databind.ObjectMapper;
import kubemoot.ai.mcpgateway.controller.ToolController;
import org.junit.jupiter.api.Test;

import java.util.Map;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertNull;
import java.util.LinkedHashMap;

/** The caller's {@code _meta} reaches the upstream tools/call unchanged, and is absent when the caller sent none. */
class McpMessageToolsCallTest {

    private static final Map<String, Object> ARGS = Map.of("topic", "kubernetes");

    @Test
    void validRequesterKeysAreForwarded() {
        Map<String, Object> meta = Map.of("timeZone", "America/Los_Angeles", "requestDate", "2026-10-24");
        var call = ToolCall.of("find_released", ARGS, meta);
        assertEquals("find_released", call.name());
        assertEquals(meta, call.metaOrNull());
        assertEquals(ARGS, call.arguments());
    }

    @Test
    void noMetaMeansNoMetaKey() {
        assertFalse((ToolCall.of("find_released", ARGS, null).metaOrNull() != null));
    }

    @Test
    void emptyMetaMeansNoMetaKey() {
        assertFalse((ToolCall.of("find_released", ARGS, Map.of()).metaOrNull() != null));
    }

    @Test
    void restBodyCarriesMetaUnderTheMcpKey() throws Exception {
        var body = "{\"arguments\":{\"topic\":\"k8s\"},\"_meta\":{\"timeZone\":\"Not/AZone\"}}";
        var request = new ObjectMapper().readValue(body, ToolController.ToolCallRequest.class);
        assertEquals(Map.of("timeZone", "Not/AZone"), request.meta());
    }

    @Test
    void restBodyWithoutMetaStillParses() throws Exception {
        var request = new ObjectMapper().readValue("{\"arguments\":{}}", ToolController.ToolCallRequest.class);
        assertNull(request.meta());
    }

    private static Map<String, Object> forwarded(Map<String, Object> meta) {
        return ToolCall.of("t", ARGS, meta).metaOrNull();
    }

    @Test
    void forgedExtraKeysAreDropped() {
        var meta = new LinkedHashMap<String, Object>();
        meta.put("timeZone", "Europe/Paris");
        meta.put("authorization", "Bearer x");
        meta.put("progressToken", "p");
        assertEquals(Map.of("timeZone", "Europe/Paris"), forwarded(meta));
    }

    @Test
    void onlyForgedKeysMeansNoMetaKey() {
        assertFalse((ToolCall.of("t", ARGS, Map.of("authorization", "x")).metaOrNull() != null));
    }

    @Test
    void invalidZoneIsDropped() {
        assertEquals(Map.of("requestDate", "2026-10-24"),
                forwarded(Map.of("timeZone", "Mars/Base", "requestDate", "2026-10-24")));
    }

    @Test
    void fiveDigitYearIsRejected() {
        assertNull(ToolCall.of("t", ARGS,
                Map.of("localDateTime", "+12345-01-01T00:00:00", "requestDate", "12345-01-01")).metaOrNull());
    }

    @Test
    void overLongValuesAreRejected() {
        var longZone = "America/" + "x".repeat(100);
        var longLocal = "2026-10-24T09:00:00." + "1".repeat(40);
        assertNull(ToolCall.of("t", ARGS,
                Map.of("timeZone", longZone, "localDateTime", longLocal)).metaOrNull());
    }

    @Test
    void nonMapOrNonStringValuesAreDropped() {
        assertNull(ToolCall.of("t", ARGS, "not a map").metaOrNull());
        assertNull(ToolCall.of("t", ARGS, Map.of("timeZone", 5)).metaOrNull());
    }

    private static final String PREFIX = "crew-homelab-pilot/homelab-pilot/0071d018-24cb-4532-a560-fc12a788e654/";

    @Test
    void workspacePrefixOfAThreadIsForwarded() {
        assertEquals(Map.of("workspacePrefix", PREFIX), forwarded(Map.of("workspacePrefix", PREFIX)));
    }

    @Test
    void malformedWorkspacePrefixIsDropped() {
        for (String bad : new String[] {"", "ns/crew/thread", "ns/crew/", "ns/crew/thread/extra/", "ns/../thread/",
                "ns/./thread/", "ns/crew/*/", "ns/crew/thr ead/", "/crew/thread/", "ns/crew/" + "x".repeat(600) + "/"}) {
            assertNull(ToolCall.of("t", ARGS, Map.of("workspacePrefix", bad)).metaOrNull(),
                    "prefix [" + bad + "] must be dropped");
        }
        assertNull(ToolCall.of("t", ARGS, Map.of("workspacePrefix", 7)).metaOrNull());
    }
}
