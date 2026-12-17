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

    private static String questionLines(RecheckState.Question... questions) {
        var state = new DiscussionOrchestrator.ThreadState("t1");
        for (var q : questions) {
            state.recheck.restore(q, false);
        }
        return DiscussionOrchestrator.buildSignalContext(state, 0, "[]");
    }

    @Test
    void anAnsweredAndAnOpenQuestionKeepTheirWords() {
        String context = questionLines(
                new RecheckState.Question("t/q1", "alice", "bob", "is it up?", "", "yes", "AGREE"),
                new RecheckState.Question("t/q2", "alice", "carol", "is it down?", "", null, null));

        assertTrue(context.contains("- Clarifying questions: 2\n"
                + "  - alice asked bob: is it up? -> answered with a revised finding (AGREE)\n"
                + "  - alice asked carol: is it down? -> not answered; recorded as alice's concern\n"), context);
    }

    @Test
    void aReengagementKeepsItsWordsForEachAnswer() {
        String concern = "alice's concern touched bob's domain, which had not weighed in: it leaks -> ";
        String context = questionLines(
                RecheckState.Question.reengagement("t/q1", "alice", "bob", "it leaks"),
                RecheckState.Question.reengagement("t/q2", "alice", "bob", "it leaks").answered("AGREE", ""),
                RecheckState.Question.reengagement("t/q3", "alice", "bob", "it leaks").answered("AGREE", "it does"));

        assertTrue(context.contains("  - " + concern + "bob did not answer\n"), context);
        assertTrue(context.contains("  - " + concern + "bob answered (AGREE) and gave no text\n"), context);
        assertTrue(context.contains("  - " + concern + "bob answered (AGREE): it does\n"), context);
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
