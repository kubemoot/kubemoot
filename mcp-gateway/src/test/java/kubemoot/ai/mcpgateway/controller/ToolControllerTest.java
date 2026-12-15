package kubemoot.ai.mcpgateway.controller;

import io.modelcontextprotocol.spec.McpSchema;
import kubemoot.ai.mcpgateway.model.ToolReply;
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

    private static McpSchema.CallToolResult withContent(McpSchema.Content... parts) {
        return new McpSchema.CallToolResult(List.of(parts), null, null, null);
    }

    private static McpSchema.TextContent text(String value) {
        return new McpSchema.TextContent(value);
    }

    @Test
    void nullResultReturnsEmptyString() {
        assertEquals("", ToolController.extractContent(null));
    }

    @Test
    void singleTextItemIsExtracted() {
        assertEquals("hello", ToolController.extractContent(withContent(text("hello"))));
    }

    @Test
    void multipleTextItemsAreJoinedByNewline() {
        assertEquals("line1\nline2", ToolController.extractContent(withContent(text("line1"), text("line2"))));
    }

    @Test
    void itemsWithoutTextAreSkipped() {
        var image = new McpSchema.ImageContent(null, "AAAA", "image/png", null);
        assertEquals("kept", ToolController.extractContent(withContent(image, text("kept"))));
    }

    @Test
    void allItemsWithoutTextYieldEmptyString() {
        var image = new McpSchema.ImageContent(null, "AAAA", "image/png", null);
        assertEquals("", ToolController.extractContent(withContent(image)));
    }

    @Test
    void mapWithoutListContentFallsBackToToString() {
        Map<String, Object> structured = Map.of("content", "plain-string");
        var result = new McpSchema.CallToolResult(List.of(), null, structured, null);
        assertEquals(structured.toString(), ToolController.extractContent(result));
    }

    @Test
    void nonMapResultFallsBackToToString() {
        assertEquals("42", ToolController.extractContent(new McpSchema.CallToolResult(List.of(), null, 42, null)));
    }

    private static ToolReply result(String text, Boolean isError) {
        return ToolReply.of(new McpSchema.CallToolResult(List.of(text(text)), isError, null, null));
    }

    @Test
    void upstreamIsErrorTruePassesThrough() {
        var out = ToolController.toToolCallResponse(result("Input validation error: n_items", true));
        assertTrue(out.isError());
        assertEquals("Input validation error: n_items", out.content());
    }

    @Test
    void jsonRpcErrorIsAnErrorWithTheUpstreamMessage() {
        var out = ToolController.toToolCallResponse(ToolReply.failed(-32602, "Invalid params"));
        assertTrue(out.isError());
        assertEquals("Invalid params", out.content());
    }

    @Test
    void normalResultIsNotAnError() {
        assertFalse(ToolController.toToolCallResponse(result("ok", null)).isError());
        assertFalse(ToolController.toToolCallResponse(result("ok", false)).isError());
    }

    @Test
    void nonBooleanIsErrorIsNotTreatedAsAnError() throws Exception {
        // A flag the server left null is no error; the SDK decodes the reply, so a malformed flag is the SDK's to reject.
        var decoded = io.modelcontextprotocol.json.McpJsonDefaults.getMapper().readValue(
            "{\"content\":[{\"type\":\"text\",\"text\":\"ok\"}],\"isError\":null}",
            McpSchema.CallToolResult.class);
        assertFalse(ToolController.toToolCallResponse(ToolReply.of(decoded)).isError());
        assertFalse(ToolController.toToolCallResponse(ToolReply.of(
            new McpSchema.CallToolResult(List.of(text("plain")), null, null, null))).isError());
    }

    @Test
    void outcomeLineNamesServerResultAndDurationForASuccessWithoutQuotingIt() {
        var line = ToolController.outcomeLine("oreilly-person-mcp", "search_oreilly_content",
            new ToolController.ToolCallResponse(false, "secret result text"), java.time.Duration.ofMillis(412));
        assertEquals("Tool call outcome: search_oreilly_content server=oreilly-person-mcp result=ok ms=412", line);
    }

    @Test
    void outcomeLineGivesTheFirstLineOfAnErrorBounded() {
        var reason = "O'Reilly rejected your sign-in. Connect again.\nsecond line";
        var line = ToolController.outcomeLine("oreilly-person-mcp", "search_oreilly_content",
            new ToolController.ToolCallResponse(true, reason), java.time.Duration.ofMillis(7));
        assertTrue(line.contains("result=error ms=7"));
        assertTrue(line.contains("reason=\"O'Reilly rejected your sign-in. Connect again.\""));
        assertFalse(line.contains("second line"));
        var longLine = ToolController.outcomeLine("s", "t",
            new ToolController.ToolCallResponse(true, "x".repeat(500)), java.time.Duration.ZERO);
        assertTrue(longLine.length() < 260);
    }

    @Test
    void outcomeLineCutsACredentialOutOfTheReason() {
        var line = ToolController.outcomeLine("s", "t",
            new ToolController.ToolCallResponse(true, "refused: Bearer abc.def.ghi"), java.time.Duration.ZERO);
        assertFalse(line.contains("abc.def.ghi"));
        assertTrue(line.contains("<redacted>"));
    }

    @Test
    void outcomeLineSurvivesAnErrorWithNoText() {
        var line = ToolController.outcomeLine("s", "t",
            new ToolController.ToolCallResponse(true, null), java.time.Duration.ZERO);
        assertTrue(line.contains("reason=\"\""));
    }
}
