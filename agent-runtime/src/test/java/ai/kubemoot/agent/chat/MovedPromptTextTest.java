package ai.kubemoot.agent.chat;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;

import ai.kubemoot.agent.mcp.WorkspaceTools;
import ai.kubemoot.agent.prompt.PromptFileException;
import ai.kubemoot.agent.prompt.PromptFiles;
import java.nio.file.Files;
import java.nio.file.Path;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;

/**
 * The words of the stand-in, the table preview, the call manifest and the compaction note come from
 * the base prompt files. Each test holds the text the code wrote before the move as a literal, so the
 * model receives the same bytes, and the markers the runtime matches on come from the same files.
 */
class MovedPromptTextTest {

    @AfterEach
    void restoreDirectory() {
        PromptFiles.useDirectory(null);
    }

    @Test
    void standInKeepsItsWordsByteForByte() {
        String text = "line one\nline two\nline three\n";
        String expected = "[pods_list] The full result does not fit the context window and is not shown here.\n"
                + "Size: 29 bytes, 3 lines.\n"
                + "Stored as workspace artifact a/001-pods_list.\n"
                + "The full result was not posted to the table.\n"
                + "First 20 lines (cut at 1500 characters):\nline one\nline two\nline three\n"
                + "You have seen only this view. If this was the right call for the question, say what the view shows"
                + " and stop. If you need a part of the result, ask the tool for less (a selector, a filter or a"
                + " narrower query).";

        assertEquals(expected, ToolResultStandIn.of("pods_list", text, true, "a/001-pods_list"));
        assertTrue(ToolResultStandIn.of("t", "[1,2,3]", false).contains("Size: 7 bytes, 1 lines, 3 items.\n"));
    }

    @Test
    void standInMarkerIsTheFilesAndMatchesTheStandIn() {
        assertEquals("The full result does not fit the context window and is not shown here", ToolResultStandIn.marker());
        assertTrue(ToolResultStandIn.isStandIn(ToolResultStandIn.of("t", "x")));
        assertFalse(ToolResultStandIn.isStandIn("an ordinary result"));
    }

    @Test
    void compactionNoteKeepsItsMarker() {
        String note = ToolResultCompaction.note("pods_list", 1200);

        assertTrue(note.contains("The earlier pods_list result (about 1200 tokens) was removed from the context window because"), note);
        assertTrue(ToolResultCompaction.isNote(note));
        assertFalse(ToolResultCompaction.isNote("an ordinary result"));
    }

    @Test
    void tablePreviewKeepsItsWords() {
        String table = "NAME   STATUS\nweb-1  Running\n";
        assertTrue(TablePreview.of(table).startsWith("1 row. Columns shown: NAME, STATUS."), TablePreview.of(table));
        assertEquals("Table preview: x", ToolResultStandIn.tablePreview("x"));
        assertTrue(ToolResultBudget.fullError("pods_list", 10, 5, "x").contains(" Table preview: x"));
    }

    @Test
    void callManifestNotesKeepTheirWords() {
        assertEquals("the agent does not store results and this one is not shown here, so it is not available",
                CallManifest.notKeptNote());
        assertEquals("the result could not be written to the workspace and is not available", CallManifest.writeFailedNote());
        assertEquals("each call's full arguments (the program of " + WorkspaceTools.CODE_TOOL + ", the query, the parameters)"
                + " are stored under its key followed by .call (the call= key), read like any result", CallManifest.workingNote());
        assertEquals("The results are stored under these keys", CallManifest.footerPrefix());
        assertEquals("[NO CALL agent=compute tools=8: the agent called none of its tools, so this finding rests on what the"
                + " model already knew, not on anything read or computed in this discussion]", CallManifest.noCallLine("compute", 8));
        assertEquals("[EMPTY RESULT]\n(empty: the call succeeded and returned nothing)\n[END RESULT]", CallManifest.emptyResultText());
        assertEquals("[FAILED RESULT]\n(the call failed and returned no text)\n[END RESULT]", CallManifest.failedNoTextText());
    }

    @Test
    void omittedLinesKeepTheirWordsAndTheirPatternsMatchThem() {
        assertEquals("\n[3 more calls under the prefix]", CallManifest.omittedLine(3));
        assertEquals("\n[3 more calls not listed; this agent stores no results, so theirs are not available]",
                CallManifest.omittedUnstoredLine(3));
        assertTrue(CallManifest.omittedLinePattern().matcher(CallManifest.omittedLine(14)).find());
        assertTrue(CallManifest.omittedUnstoredLinePattern().matcher(CallManifest.omittedUnstoredLine(14)).find());
        assertFalse(CallManifest.omittedLinePattern().matcher(CallManifest.omittedUnstoredLine(14)).find());
    }

    @Test
    void footerLineMatchesTheFooterTheLedgerWrites() {
        String footer = "\n" + CallManifest.footerPrefix() + "; a result not shown above is only in its file, and "
                + CallManifest.workingNote() + ". Read a key with " + WorkspaceTools.QUERY
                + " (SQL; the columns are listed on the call line, and " + WorkspaceTools.DESCRIBE + " lists every one), "
                + WorkspaceTools.HEAD + ", " + WorkspaceTools.TAIL + ", " + WorkspaceTools.GREP + ", or "
                + WorkspaceTools.CODE_TOOL + " over the file " + WorkspaceTools.MOUNT + "/<key>"
                + "; the key a/*-<tool> reads every call of one tool as one table.";
        ToolCallLedger ledger = new ToolCallLedger(null, "t", "a");

        assertTrue(CallManifest.footerLine().matcher("body" + footer).find());
        assertEquals("body", CallManifest.footerLine().matcher("body" + footer).replaceAll(""));
        assertFalse(ledger.manifest().contains(CallManifest.footerPrefix()), "an agent that stores nothing has no footer");
    }

    @Test
    void aMissingFileOrSectionIsAnErrorNeverADefault(@TempDir Path empty) throws Exception {
        PromptFiles.useDirectory(empty);
        assertThrows(PromptFileException.class, CallManifest::notKeptNote);
        assertThrows(PromptFileException.class, () -> ToolResultStandIn.of("t", "x"));
        assertThrows(PromptFileException.class, () -> TablePreview.of("NAME   STATUS\nweb-1  Running\n"));
        assertThrows(PromptFileException.class, () -> ToolResultCompaction.isNote("x"));

        Files.writeString(empty.resolve("call-manifest.md"), "<!-- section: other -->\nx\n");
        PromptFiles.useDirectory(empty);
        assertThrows(PromptFileException.class, CallManifest::footerPrefix);
        assertThrows(PromptFileException.class, () -> CallManifest.omittedLine(1));
    }

    private static final String OLD_FOOTER = "The results are stored under these keys; a result not shown above is only in its file,"
            + " and each call's full arguments (the program of execute_code, the query, the parameters) are stored under"
            + " its key followed by .call (the call= key), read like any result. Read a key with workspace_query"
            + " (SQL; the columns are listed on the call line, and workspace_describe lists every one), workspace_head,"
            + " workspace_tail, workspace_grep, or execute_code over the file /kubemoot/workspace/<key>";

    @Test
    void theManifestFooterKeepsItsWordsWithAndWithoutAKeyPrefix() {
        var stored = new ToolCallLedger(new ChatServiceCallFilesTest.FakeStore(), "th", "agent-x");
        stored.recordCall(new ToolCallLedger.Call("pods_list", "id", "{}", java.time.Instant.EPOCH, 1), "[]", false, 1_000_000);
        var unreserved = new ChatServiceCallFilesTest.FakeStore();
        unreserved.failReserve = true;
        var none = new ToolCallLedger(unreserved, "th", "agent-x");
        none.recordCall(new ToolCallLedger.Call("pods_list", "id", "{}", java.time.Instant.EPOCH, 1), "[]", false, 1_000_000);

        assertTrue(stored.manifest().endsWith("\n" + OLD_FOOTER
                + "; the key agent-x/*-<tool> reads every call of one tool as one table."), stored.manifest());
        assertTrue(none.manifest().endsWith("\n" + OLD_FOOTER + "."), none.manifest());
    }

    @Test
    void aMarkerSectionWithoutItsPlaceholderOrMarkerIsAnErrorWhenRead(@TempDir Path dir) throws Exception {
        PromptFiles.useDirectory(dir);
        Files.writeString(dir.resolve("tool-result-standin.md"), "<!-- section: marker -->\nm\n\n<!-- section: header -->\n[${tool}] gone\n");
        Files.writeString(dir.resolve("tool-result-limits.md"),
                "<!-- section: marker -->\nm\n\n<!-- section: compacted -->\n${tool} ${tokens} gone\n");
        Files.writeString(dir.resolve("call-manifest.md"), "<!-- section: footer-prefix -->\np\n\n<!-- section: footer -->\nno prefix here\n"
                + "\n<!-- section: omitted -->\nmore calls\n\n<!-- section: key-hint -->\n;${prefix}\n\n<!-- section: working-note -->\nw\n");

        var header = assertThrows(PromptFileException.class, () -> ToolResultStandIn.of("t", "x", false));
        assertTrue(header.getMessage().contains("${marker}"), header.getMessage());
        var compacted = assertThrows(PromptFileException.class, () -> ToolResultCompaction.note("t", 5));
        assertTrue(compacted.getMessage().contains("${marker}"), compacted.getMessage());
        var footer = assertThrows(PromptFileException.class, () -> footerOf());
        assertTrue(footer.getMessage().contains("${footer_prefix}"), footer.getMessage());
        var count = assertThrows(PromptFileException.class, CallManifest::omittedLinePattern);
        assertTrue(count.getMessage().contains("${count}"), count.getMessage());
    }

    private static String footerOf() {
        var ledger = new ToolCallLedger(new ChatServiceCallFilesTest.FakeStore(), "th", "agent-x");
        ledger.recordCall(new ToolCallLedger.Call("t", "id", "{}", java.time.Instant.EPOCH, 1), "[]", false, 1_000_000);
        return ledger.manifest();
    }
}
