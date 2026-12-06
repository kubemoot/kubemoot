package ai.kubemoot.agent.modelserver;

import org.junit.jupiter.api.Test;

import static org.junit.jupiter.api.Assertions.assertEquals;

/** The kind of work of a call: declared by the agent, or derived once from its role and phase. */
class AgentWorkTest {

    @Test
    void onlyGatheringAndCalculatingRestOnACall() {
        assertEquals(true, AgentWork.restsOnCalls("gather"));
        assertEquals(true, AgentWork.restsOnCalls("calculate"));
        assertEquals(false, AgentWork.restsOnCalls("fact-check"));
        assertEquals(false, AgentWork.restsOnCalls("answer"));
        assertEquals(false, AgentWork.restsOnCalls("triage"));
        assertEquals(false, AgentWork.restsOnCalls("review"), "the old word is read as fact-check by effective(), never passed here");
        assertEquals(false, AgentWork.restsOnCalls("nonsense"));
        assertEquals(false, AgentWork.restsOnCalls(""));
        assertEquals(false, AgentWork.restsOnCalls("  "));
        assertEquals(false, AgentWork.restsOnCalls(null));
    }

    @Test
    void theVocabularyIsTheFiveWordsAnAgentDeclares() {
        assertEquals(java.util.List.of("gather", "calculate", "fact-check", "answer", "triage"), AgentWork.WORDS);
    }

    @Test
    void withNoWordDeclared_aWorkerInEvaluationGathers() {
        assertEquals("gather", AgentWork.effective(null, "tooler", false, false));
        assertEquals("gather", AgentWork.effective("", "researcher", false, false));
        assertEquals("gather", AgentWork.effective(null, "generic", false, false));
        assertEquals("gather", AgentWork.effective(null, null, false, false));
    }

    @Test
    void withNoWordDeclared_anAnalystInTheCheckingStepFactChecks() {
        assertEquals("fact-check", AgentWork.effective(null, "analyst", false, false));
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
        assertEquals("fact-check", AgentWork.effective("fact-check", "tooler", false, false));
        assertEquals("gather", AgentWork.effective("gather", "coordinator", true, false));
        assertEquals("calculate", AgentWork.effective(" Calculate ", "tooler", false, false));
    }

    @Test
    void theOldWordForFactCheckReadsAsFactCheck() {
        assertEquals("fact-check", AgentWork.effective("review", "tooler", false, false));
        assertEquals("fact-check", AgentWork.effective(" Review ", "coordinator", true, false));
    }

    @Test
    void aWordOutsideTheVocabularyIsIgnored_theDerivedOneStands() {
        assertEquals("fact-check", AgentWork.effective("summarize", "analyst", false, false));
        assertEquals("gather", AgentWork.effective("qwen3:14b", "tooler", false, false));
    }

    private static java.util.List<String> enumAt(com.fasterxml.jackson.databind.JsonNode node) {
        var words = new java.util.ArrayList<String>();
        node.path("enum").forEach(w -> words.add(w.asText()));
        return words;
    }

    @Test
    void theBusSchemasListTheSameWords_theOperatorTestChecksTheCrdAgainstThem() throws Exception {
        var mapper = new com.fasterxml.jackson.databind.ObjectMapper();
        var schemas = java.nio.file.Path.of("..", "operator", "pkg", "bus", "schema");
        var shared = mapper.readTree(schemas.resolve("work.json").toFile());
        var call = mapper.readTree(schemas.resolve("placement-call.json").toFile());
        var metadata = mapper.readTree(schemas.resolve("discussion-metadata.json").toFile());
        var withOldWord = new java.util.ArrayList<>(AgentWork.WORDS);
        withOldWord.add(AgentWork.LEGACY_REVIEW);
        assertEquals(withOldWord, enumAt(shared), "work.json: the vocabulary and the old word kept for one release");
        assertEquals("work.json", call.path("properties").path("work").path("$ref").asText(), "placement-call.json");
        assertEquals("work.json", metadata.path("properties").path("work").path("$ref").asText(), "discussion-metadata.json");
        assertEquals("work.json", metadata.path("definitions").path("ReceiptAgent")
                .path("properties").path("work").path("$ref").asText(), "the receipt agent line");
    }
}
