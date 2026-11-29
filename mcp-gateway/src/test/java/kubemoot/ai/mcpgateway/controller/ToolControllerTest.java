package kubemoot.ai.mcpgateway.controller;

import kubemoot.ai.mcpgateway.model.McpMessage;
import org.junit.jupiter.api.Test;

import java.util.List;
import java.util.Map;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

/**
 * Focused unit tests for {@link ToolController#extractContent(Object)}.
 * Plain JUnit (no Spring context) so the pure extraction logic is exercised directly.
 */
class ToolControllerTest {

    @Test
    void nullResultReturnsEmptyString() {
        assertEquals("", ToolController.extractContent(null));
    }

    @Test
    void singleTextItemIsExtracted() {
        Object result = Map.of("content", List.of(Map.of("type", "text", "text", "hello")));
        assertEquals("hello", ToolController.extractContent(result));
    }

    @Test
    void multipleTextItemsAreJoinedByNewline() {
        Object result = Map.of("content", List.of(
            Map.of("text", "line1"),
            Map.of("text", "line2")
        ));
        assertEquals("line1\nline2", ToolController.extractContent(result));
    }

    @Test
    void itemsWithoutTextAreSkipped() {
        java.util.List<Object> items = new java.util.ArrayList<>();
        items.add(Map.of("type", "image"));
        items.add(Map.of("text", "kept"));
        items.add("not-a-map");
        Object result = Map.of("content", items);
        assertEquals("kept", ToolController.extractContent(result));
    }

    @Test
    void allItemsWithoutTextYieldEmptyString() {
        Object result = Map.of("content", List.of(Map.of("type", "image")));
        assertEquals("", ToolController.extractContent(result));
    }

    @Test
    void mapWithoutListContentFallsBackToToString() {
        Map<String, Object> result = Map.of("content", "plain-string");
        assertEquals(result.toString(), ToolController.extractContent(result));
    }

    @Test
    void nonMapResultFallsBackToToString() {
        assertEquals("42", ToolController.extractContent(42));
    }

    private static Map<String, Object> result(String text, Object isError) {
        Map<String, Object> r = new java.util.HashMap<>();
        r.put("content", List.of(Map.of("type", "text", "text", text)));
        if (isError != null) {
            r.put("isError", isError);
        }
        return r;
    }

    @Test
    void upstreamIsErrorTruePassesThrough() {
        var out = ToolController.toToolCallResponse(McpMessage.response(1, result("Input validation error: n_items", true)));
        assertTrue(out.isError());
        assertEquals("Input validation error: n_items", out.content());
    }

    @Test
    void jsonRpcErrorIsAnErrorWithTheUpstreamMessage() {
        var out = ToolController.toToolCallResponse(McpMessage.error(1, -32602, "Invalid params"));
        assertTrue(out.isError());
        assertEquals("Invalid params", out.content());
    }

    @Test
    void normalResultIsNotAnError() {
        assertFalse(ToolController.toToolCallResponse(McpMessage.response(1, result("ok", null))).isError());
        assertFalse(ToolController.toToolCallResponse(McpMessage.response(1, result("ok", false))).isError());
    }

    @Test
    void nonBooleanIsErrorIsNotTreatedAsAnError() {
        assertFalse(ToolController.toToolCallResponse(McpMessage.response(1, result("ok", "true"))).isError());
        assertFalse(ToolController.toToolCallResponse(McpMessage.response(1, "plain")).isError());
    }
}
