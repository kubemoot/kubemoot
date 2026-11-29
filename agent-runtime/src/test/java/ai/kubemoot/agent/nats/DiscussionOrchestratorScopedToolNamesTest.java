package ai.kubemoot.agent.nats;

import org.junit.jupiter.api.Test;

import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

/** A server-prefixed tool name or a server named in a failure never reaches the answer's closing note. */
class DiscussionOrchestratorScopedToolNamesTest {

    private static final String RESUMES = "[{\"name\":\"library-search\","
            + "\"description\":\"Searches the O'Reilly catalog for books and courses\"}]";

    @Test
    void aFailureThatNamesServersAndPrefixedToolsShowsOnlyTheDeclaredDescription() {
        var state = new DiscussionOrchestrator.ThreadState("t1");
        state.failureSignals.put("library-search",
                "Tools unavailable: agent library-search declares search_oreilly_content but the MCP tool source"
                        + " does not offer it. search_oreilly_content is offered by several servers"
                        + " (oreilly-mcp, oreilly-person-mcp); declare it as <server>/search_oreilly_content.");
        state.failedSources.add("oreilly-person-mcp__search_oreilly_content");

        var note = DiscussionOrchestrator.failedSourcesNote(state, RESUMES);

        assertTrue(note.contains("Searches the O'Reilly catalog"), note);
        assertFalse(note.contains("oreilly-mcp"), note);
        assertFalse(note.contains("oreilly-person-mcp"), note);
        assertFalse(note.contains("__"), note);
        assertFalse(note.contains("search_oreilly_content"), note);
    }
}
