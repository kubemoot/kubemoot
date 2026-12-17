package ai.kubemoot.agent.nats;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;

import ai.kubemoot.agent.prompt.PromptFileException;
import ai.kubemoot.agent.prompt.PromptFiles;
import java.nio.file.Files;
import java.nio.file.Path;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;

/** The headings and notes of the context a turn gathers come from context-blocks.md, in the words the code held before. */
class ContextBlocksTest {

    @AfterEach
    void restoreDirectory() {
        PromptFiles.useDirectory(null);
    }

    @Test
    void theCatalogOfACrewOfOneIsTheSameStatement() {
        assertEquals("(none: you are the only member of this crew)", DiscussionOrchestrator.noOtherAgents());
    }

    @Test
    void theSkillsHeadingAndEachSkillHeadingKeepTheirWords(@TempDir Path dir) throws Exception {
        Files.writeString(dir.resolve("k8s.txt"), "Use kubectl.");
        String text = new SkillBodyLoader(dir.toString()).load(java.util.List.of("k8s"));

        assertEquals("Skills context for this discussion:\n\n--- Skill: k8s ---\nUse kubectl.\n\n", text);
    }

    @Test
    void reviewNotConvenedKeepsItsWords() {
        var state = new DiscussionOrchestrator.ThreadState("t1");
        state.reviewBasis = ReviewConvening.BASIS_NONE;

        String context = DiscussionOrchestrator.buildSignalContext(state, 0, "[]");

        assertTrue(context.contains("- Review: not convened; every finding agreed and no reviewer's declared domain is touched"
                + " by this answer, so nobody other than the agents named above checked it\n"), context);
    }

    @Test
    void aMissingFileOrSectionIsAnErrorNeverADefault(@TempDir Path empty) throws Exception {
        PromptFiles.useDirectory(empty);
        assertThrows(PromptFileException.class, DiscussionOrchestrator::noOtherAgents);

        Files.writeString(empty.resolve("context-blocks.md"), "<!-- section: skills -->\nx\n");
        PromptFiles.useDirectory(empty);
        var e = assertThrows(PromptFileException.class, () -> PromptFiles.section("context-blocks.md", "rag-none"));
        assertTrue(e.getMessage().contains("rag-none"), e.getMessage());
    }
}
