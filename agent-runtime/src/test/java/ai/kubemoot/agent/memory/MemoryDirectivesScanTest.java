package ai.kubemoot.agent.memory;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTimeoutPreemptively;
import static org.junit.jupiter.api.Assertions.assertTrue;

import java.time.Duration;
import java.util.List;
import org.junit.jupiter.api.Test;

/** The directive grammar is scanned line by line, so a model's long near-miss output cannot make it backtrack. */
class MemoryDirectivesScanTest {

    @Test
    void leadingWhiteSpaceAndPaddingAroundTheBarsAreAllowed() {
        List<MemoryDirectives.Directive> ds = MemoryDirectives.parse("  \tREMEMBER:   gpu  |  rig0 |   5090 | 32 GB   \r\n");
        assertEquals(List.of(new MemoryDirectives.Directive(false, "gpu", "rig0", "5090 | 32 GB")), ds);
    }

    @Test
    void aFieldLeftEmptyOrAMissingBarIsNotADirective() {
        assertTrue(MemoryDirectives.parse("REMEMBER: | k | v").isEmpty());
        assertTrue(MemoryDirectives.parse("REMEMBER: t |   | v").isEmpty());
        assertTrue(MemoryDirectives.parse("REMEMBER: t | k |   ").isEmpty());
        assertTrue(MemoryDirectives.parse("REMEMBER: t | k").isEmpty());
        assertTrue(MemoryDirectives.parse("REMEMBER_PERSON: t").isEmpty());
    }

    @Test
    void aPersonDirectiveIsNotACrewDirective() {
        List<MemoryDirectives.Directive> ds = MemoryDirectives.parse("REMEMBER_PERSON: style | tone | terse");
        assertEquals(1, ds.size());
        assertTrue(ds.get(0).person());
    }

    @Test
    void stripSwallowsTheBlankLinesBeforeADirectiveAndLeavesTheRest() {
        assertEquals("a\n\nb", MemoryDirectives.strip("a\n\n\nREMEMBER: t | k | v\nb"));
        assertEquals("only", MemoryDirectives.strip("only\nREMEMBER: t | k | v"));
        assertEquals("REMEMBER: broken", MemoryDirectives.strip("REMEMBER: broken"));
    }

    @Test
    void longNearMatchingOutputIsReadQuickly() {
        String blanks = "REMEMBER:" + " ".repeat(300_000) + "x";
        String bars = "REMEMBER: a" + " |".repeat(150_000);
        String lines = "REMEMBER: a | b |" + "\n \t".repeat(100_000);
        assertTimeoutPreemptively(Duration.ofSeconds(2), () -> {
            assertTrue(MemoryDirectives.parse(blanks).isEmpty());
            assertTrue(MemoryDirectives.parse(bars).isEmpty());
            assertTrue(MemoryDirectives.parse(lines).isEmpty());
            MemoryDirectives.strip(blanks + "\n" + bars + "\n" + lines);
        });
    }

    @Test
    void aDirectiveIsOneLineAndNoFieldRunsOntoTheNext() {
        // The old regular expression let a field run across a line break; the grammar taught to the model
        // (MemoryPrompt) is one line, so a directive split over two lines is no directive.
        assertTrue(MemoryDirectives.parse("REMEMBER: t | k |\nvalue").isEmpty());
        assertTrue(MemoryDirectives.parse("REMEMBER:\nt | k | v").isEmpty());
        assertEquals("REMEMBER: t | k |\nvalue", MemoryDirectives.strip("REMEMBER: t | k |\nvalue"));
    }

    @Test
    void whiteSpaceIsWhatCharacterIsWhitespaceSays() {
        // Records the behavior: leading and padding white space is Java's Character.isWhitespace, which
        // counts U+2003 (em space) and not U+00A0 (no-break space).
        assertEquals(1, MemoryDirectives.parse("\u2003REMEMBER: t | k | v").size());
        assertEquals(1, MemoryDirectives.parse("REMEMBER:\u2003t\u2003|\u2003k\u2003|\u2003v\u2003").size());
        assertTrue(MemoryDirectives.parse("\u00A0REMEMBER: t | k | v").isEmpty());
        assertEquals("\u00A0t", MemoryDirectives.parse("REMEMBER: \u00A0t | k | v").get(0).topic());
    }
}
