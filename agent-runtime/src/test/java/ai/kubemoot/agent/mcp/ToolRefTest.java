package ai.kubemoot.agent.mcp;

import org.junit.jupiter.api.Test;

import java.util.Optional;

import static org.junit.jupiter.api.Assertions.assertEquals;

class ToolRefTest {

    @Test
    void aServerAndToolEntryIsSplitAtTheFirstSlashOnly() {
        assertEquals(Optional.of(new ToolRef("s", "t")), ToolRef.parseDeclared("s/t"));
        assertEquals(Optional.of(new ToolRef("s", "t/u")), ToolRef.parseDeclared("s/t/u"));
    }

    @Test
    void aNullEntryNamesNoServer() {
        assertEquals(Optional.empty(), ToolRef.parseDeclared(null));
    }

    @Test
    void aBareOrIncompleteEntryNamesNoServer() {
        for (String entry : new String[] {"t", "/t", "s/", "", null}) {
            assertEquals(Optional.empty(), ToolRef.parseDeclared(entry), String.valueOf(entry));
        }
    }

    @Test
    void theModelNameJoinsServerAndToolWithTwoUnderscores() {
        assertEquals("s__t", new ToolRef("s", "t").prefixed());
        assertEquals("s/t", new ToolRef("s", "t").qualified());
    }
}
