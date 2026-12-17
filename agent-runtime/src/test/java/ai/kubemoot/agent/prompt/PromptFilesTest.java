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

    private static final Path SHARED = Path.of("..", "operator", "pkg", "promptfiles", "testdata", "shared");

    /** The cases the Go promptfiles test reads from the same files, so the two readers cannot drift apart. */
    @Test
    void theSharedFixtureGivesTheAnswersTheGoReaderGives() throws IOException {
        PromptFiles.useDirectory(SHARED);
        int ran = 0;
        for (String line : Files.readAllLines(SHARED.resolve("cases.txt"))) {
            if (line.isEmpty() || line.startsWith("#")) {
                continue;
            }
            String[] parts = line.split("\\|", -1);
            String want = parts[parts.length - 1].replace("\\n", "\n");
            String got = "section".equals(parts[0])
                    ? PromptFiles.section("sample.md", parts[1])
                    : PromptFiles.render("sample.md", parts[1], values(parts[2]));
            assertEquals(want, got, line);
            ran++;
        }
        assertTrue(ran > 0, "the shared fixture holds cases");
    }

    private static Map<String, String> values(String spec) {
        Map<String, String> out = new java.util.HashMap<>();
        for (String pair : spec.split(",")) {
            int at = pair.indexOf('=');
            if (at > 0) {
                out.put(pair.substring(0, at), pair.substring(at + 1));
            }
        }
        return out;
    }

    @Test
    void aSectionThatLacksAWantedTokenIsAnError() throws IOException {
        write("m.md", "<!-- section: s -->\nno token\n");
        var e = assertThrows(PromptFileException.class, () -> PromptFiles.sectionHolding("m.md", "s", "${marker}"));
        assertTrue(e.getMessage().contains("${marker}"), e.getMessage());
        write("n.md", "<!-- section: s -->\nhas ${marker}\n");
        assertEquals("has x", PromptFiles.renderHolding("n.md", "s", "${marker}", Map.of("marker", "x")));
    }

    @Test
    void parsedSectionsAreKeptPerFileAndForgottenWhenTheDirectoryChanges() throws IOException {
        write("c.md", "<!-- section: s -->\none\n");
        assertEquals("one", PromptFiles.section("c.md", "s"));
        write("c.md", "<!-- section: s -->\ntwo\n");
        assertEquals("one", PromptFiles.section("c.md", "s"), "a file is read once: a change rolls the pod");

        PromptFiles.useDirectory(dir);
        assertEquals("two", PromptFiles.section("c.md", "s"));
    }
}
