package ai.kubemoot.agent.modelserver;

import org.junit.jupiter.api.Test;

import static org.junit.jupiter.api.Assertions.assertEquals;

/** The kind of work of a call: declared by the agent, or derived once from its role and phase. */
class AgentWorkTest {

    @Test
    void theVocabularyIsTheFiveWordsTheCrdAllows() {
        assertEquals(java.util.List.of("gather", "calculate", "review", "answer", "triage"), AgentWork.WORDS);
    }

    @Test
    void withNoWordDeclared_aWorkerInEvaluationGathers() {
        assertEquals("gather", AgentWork.effective(null, "tooler", false, false));
        assertEquals("gather", AgentWork.effective("", "researcher", false, false));
        assertEquals("gather", AgentWork.effective(null, "generic", false, false));
        assertEquals("gather", AgentWork.effective(null, null, false, false));
    }

    @Test
    void withNoWordDeclared_anAnalystInReviewReviews() {
        assertEquals("review", AgentWork.effective(null, "analyst", false, false));
    }

    @Test
    void withNoWordDeclared_theCoordinatorInSynthesisAnswers() {
        assertEquals("answer", AgentWork.effective(null, "coordinator", false, false));
        assertEquals("answer", AgentWork.effective(null, "generic", true, false));
    }

    @Test
    void aTriageCallTriagesWhateverTheRoleOrDeclaredWord() {
        for (String role : new String[] {"tooler", "analyst", "coordinator", null}) {
            assertEquals("triage", AgentWork.effective(null, role, false, true));
            assertEquals("triage", AgentWork.effective("calculate", role, false, true));
        }
        assertEquals("triage", AgentWork.effective(null, "generic", true, true));
    }

    @Test
    void aDeclaredWordOverridesTheDerivedOneForTheAgentsOwnTurns() {
        assertEquals("calculate", AgentWork.effective("calculate", "analyst", false, false));
        assertEquals("review", AgentWork.effective("review", "tooler", false, false));
        assertEquals("gather", AgentWork.effective("gather", "coordinator", true, false));
        assertEquals("calculate", AgentWork.effective(" Calculate ", "tooler", false, false));
    }

    @Test
    void aWordOutsideTheVocabularyIsIgnored_theDerivedOneStands() {
        assertEquals("review", AgentWork.effective("summarize", "analyst", false, false));
        assertEquals("gather", AgentWork.effective("qwen3:14b", "tooler", false, false));
    }
}
