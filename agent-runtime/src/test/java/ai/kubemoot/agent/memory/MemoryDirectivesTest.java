package ai.kubemoot.agent.memory;

import org.junit.jupiter.api.Test;

import java.util.List;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertNull;
import static org.junit.jupiter.api.Assertions.assertTrue;

class MemoryDirectivesTest {

    @Test
    void parsesCrewDirectivesBeforePersonDirectives() {
        String text = "answer\nREMEMBER_PERSON: style | tone | terse\nREMEMBER: gpu | rig0 | 5090, 32 GB\nREMEMBER: dns | ttl | 30s";
        List<MemoryDirectives.Directive> ds = MemoryDirectives.parse(text);
        assertEquals(3, ds.size());
        assertEquals(new MemoryDirectives.Directive(false, "gpu", "rig0", "5090, 32 GB"), ds.get(0));
        assertEquals(new MemoryDirectives.Directive(false, "dns", "ttl", "30s"), ds.get(1));
        assertTrue(ds.get(2).person());
        assertEquals("terse", ds.get(2).value());
    }

    @Test
    void textWithoutADirectiveParsesToNothing() {
        assertTrue(MemoryDirectives.parse(null).isEmpty());
        assertTrue(MemoryDirectives.parse("").isEmpty());
        assertTrue(MemoryDirectives.parse("The GPU on rig0 is idle.").isEmpty());
        assertTrue(MemoryDirectives.parse("REMEMBER: only-a-topic").isEmpty(), "a directive needs topic, key and value");
        assertFalse(MemoryDirectives.hasDirective(null));
    }

    @Test
    void aDirectiveMustStartALine() {
        assertTrue(MemoryDirectives.parse("see REMEMBER: a | b | c in the notes").isEmpty());
    }

    @Test
    void stripRemovesOnlyDirectiveLines() {
        assertEquals("kept\n\nalso kept", MemoryDirectives.strip("kept\nREMEMBER: t | k | v\nREMEMBER_PERSON: t | k | v\nalso kept"));
        assertNull(MemoryDirectives.strip(null));
        assertEquals("", MemoryDirectives.strip(""));
        assertEquals("plain", MemoryDirectives.strip("plain"));
    }

    @Test
    void promptWordingIsOneForBothScopes() {
        assertTrue(MemoryPrompt.sectionHead(MemoryPrompt.Scope.CREW).startsWith("## Crew Working Memory"));
        assertTrue(MemoryPrompt.sectionHead(MemoryPrompt.Scope.PERSON).startsWith("## Facts About The Person Asking"));
        assertTrue(MemoryPrompt.sectionHead(MemoryPrompt.Scope.MOOT).startsWith("## Shared Moot Memory"));
        assertEquals("- [gpu] rig0 = 5090\n", MemoryPrompt.line("gpu", "rig0", "5090"));
        assertEquals("This crew does not keep facts about people.", MemoryPrompt.scopeNote(false, false));
        assertTrue(MemoryPrompt.scopeNote(true, false).contains("no verified person"));
        assertTrue(MemoryPrompt.scopeNote(true, true).contains("REMEMBER_PERSON:"));
    }
}
