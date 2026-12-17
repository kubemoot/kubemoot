package ai.kubemoot.agent.prompt;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;

import java.io.IOException;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.Map;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;

class PromptFilesTest {

    @TempDir
    Path dir;

    @BeforeEach
    void point() {
        PromptFiles.useDirectory(dir);
    }

    @AfterEach
    void restore() {
        PromptFiles.useDirectory(null);
    }

    private void write(String name, String content) throws IOException {
        Files.writeString(dir.resolve(name), content);
    }

    @Test
    void textIsStrippedAtBothEnds() throws IOException {
        write("a.md", "\n\nhello\nworld\n\n");
        assertEquals("hello\nworld", PromptFiles.text("a.md"));
        assertTrue(PromptFiles.exists("a.md"));
        assertFalse(PromptFiles.exists("b.md"));
    }

    @Test
    void aMissingFileIsAnErrorThatNamesTheFileAndTheCondition() {
        var e = assertThrows(PromptFileException.class, () -> PromptFiles.text("nope.md"));
        assertTrue(e.getMessage().contains("nope.md"), e.getMessage());
        assertTrue(e.getMessage().contains("BasePromptFiles"), e.getMessage());
    }

    @Test
    void placeholdersAreFilledInOnePassAndUnknownOnesStay() throws IOException {
        write("t.md", "to ${who}: ${what} ${unknown}");
        assertEquals("to ${what}: x ${unknown}", PromptFiles.render("t.md", Map.of("who", "${what}", "what", "x")));
    }

    @Test
    void aValueWithDollarsAndBackslashesIsKeptLiteral() throws IOException {
        write("t.md", "[${v}]");
        assertEquals("[a$1\\b]", PromptFiles.render("t.md", Map.of("v", "a$1\\b")));
    }

    @Test
    void sectionsAreSplitAtTheirMarkerLines() throws IOException {
        write("s.md", "<!-- section: one -->\nfirst ${x}\n\n<!-- section: two -->\n## heading\nsecond\n");
        assertEquals("first 1", PromptFiles.render("s.md", "one", Map.of("x", "1")));
        assertEquals("## heading\nsecond", PromptFiles.section("s.md", "two"));
    }

    @Test
    void aMissingSectionNamesTheSectionsThatExist() throws IOException {
        write("s.md", "<!-- section: one -->\nx");
        var e = assertThrows(PromptFileException.class, () -> PromptFiles.section("s.md", "three"));
        assertTrue(e.getMessage().contains("three") && e.getMessage().contains("one"), e.getMessage());
    }

    @Test
    void anEmptyFileIsEmptyText() throws IOException {
        write("e.md", "");
        assertEquals("", PromptFiles.text("e.md"));
    }
}
