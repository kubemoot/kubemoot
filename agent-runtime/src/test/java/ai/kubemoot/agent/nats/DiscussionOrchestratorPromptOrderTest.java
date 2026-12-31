package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.chat.ChatService;
import ai.kubemoot.agent.rag.ResumeSearchClient;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;

import java.util.List;

import static ai.kubemoot.agent.nats.PromptPartsSupport.commonPrefix;
import static ai.kubemoot.agent.nats.PromptPartsSupport.sortedLines;
import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.Mockito.mock;

/**
 * The coordinator's user prompts put what is the same for every call of the crew first, so a prompt
 * cache holds it across questions, and hold exactly the parts they held before they were reordered.
 */
class DiscussionOrchestratorPromptOrderTest {

    private static final String CATALOG = "[{\"name\":\"k8s-metrics\"},{\"name\":\"proxmox-agent\"}]";
    private static final String QUESTION_A = "Is it safe to restart the busiest namespace?";
    private static final String QUESTION_B = "How many nodes are in the cluster?";
    private static final String SHAPE = "{\"selected\": [agent names], "
            + "\"answer\": \"the reply to the person, only when selected is empty\", \"brief\": \"...\", "
            + "\"memberTasks\": {agent name: its task}, \"technologies\": [...]}";

    private DiscussionOrchestrator orchestrator;

    private static void assertNoQuestion(String shared) {
        assertTrue(!shared.contains(QUESTION_A.substring(0, 5)) && !shared.contains(QUESTION_B.substring(0, 5)),
                "no question text is in the shared prefix");
    }

    @BeforeEach
    void setUp() {
        orchestrator = new DiscussionOrchestrator(mock(NatsConnectionProvider.class),
                DiscussionOrchestratorTest.stubProperties("general"), mock(ChatService.class),
                mock(DiscussionMetrics.class), mock(LatencyTracker.class), mock(ResumeSearchClient.class));
    }

    private static DiscussionOrchestrator.ThreadState thread() {
        return new DiscussionOrchestrator.ThreadState("t1");
    }

    // --- reasoning select ---

    private String reasoning(String question) {
        return orchestrator.buildReasoningSelectPrompt(question, CATALOG, thread());
    }

    /** The prompt as it was before the reorder: the question first, then the catalog. */
    private static String reasoningBefore(String question) {
        return "User question: \"" + question + "\"\n\n"
                + "Available crew (capability catalog; toolers gather data, [analyst] agents cross-check in review):\n"
                + CATALOG + "\n\n"
                + "Follow your instructions and respond with one JSON object, no markdown fences:\n" + SHAPE;
    }

    @Test
    void theReasoningPromptHoldsTheSamePartsAsBefore() {
        assertEquals(sortedLines(reasoningBefore(QUESTION_A)), sortedLines(reasoning(QUESTION_A)));
    }

    @Test
    void theReasoningPromptsOfTwoQuestionsShareTheCatalogAsTheirPrefix() {
        String shared = commonPrefix(reasoning(QUESTION_A), reasoning(QUESTION_B));
        assertTrue(shared.contains(CATALOG), "the catalog is inside the shared prefix");
        assertTrue(shared.startsWith("Available crew"), "the prompt begins with the catalog");
        assertNoQuestion(shared);
    }

    // --- legacy advisory ---

    private String advisory(String question) {
        return orchestrator.buildLegacyAdvisoryPrompt(question, thread());
    }

    private static String advisoryBefore(String question) {
        return "Given this user query provide a brief advisory.\n\n"
                + "User query: \"" + question + "\"\n\n"
                + "Questions may span multiple layers — this is normal, not ambiguous. "
                + "Include all relevant layers so every tooler can contribute their piece.\n\n"
                + "If this is a follow-up question that references prior answers, "
                + "expand the technologies list to include ALL domains touched by the full conversation.\n\n"
                + "Respond in JSON only, no markdown fences:\n"
                + "{\"technologies\": [\"tech1\", \"tech2\"], \"layers\": [\"layer1\", \"layer2\"], "
                + "\"wisdom\": \"Brief advisory explaining how layers relate\"}";
    }

    @Test
    void theAdvisoryPromptHoldsTheSamePartsAsBefore() {
        assertEquals(sortedLines(advisoryBefore(QUESTION_A)), sortedLines(advisory(QUESTION_A)));
    }

    @Test
    void theAdvisoryPromptsOfTwoQuestionsShareTheirFixedGuidanceAsTheirPrefix() {
        String shared = commonPrefix(advisory(QUESTION_A), advisory(QUESTION_B));
        assertTrue(shared.contains("expand the technologies list to include ALL domains"));
        assertNoQuestion(shared);
    }

    // --- triage selection ---

    private String triage(String question, List<String> technologies, boolean preFiltered) {
        return orchestrator.buildTriagePrompt(question, technologies, "wisdom of " + question, CATALOG, thread(),
                preFiltered);
    }

    private static String triageBefore(String question, String technologies) {
        return "Select which tooler agents should form the subcommittee for this discussion.\n\n"
                + "User question: \"" + question + "\"\n\n"
                + "Advisory:\n- Technologies: " + technologies + "\n- Wisdom: wisdom of " + question + "\n\n"
                + "Available agent resumes:\n" + CATALOG + "\n\n"
                + "Select agents whose tools or expertise match the question. "
                + "Respond in JSON only, no markdown fences:\n"
                + "{\"agents\": [{\"name\": \"agent-name\", \"confidence\": 0.9, "
                + "\"reason\": \"Has tool X for topic Y\"}], \"overallConfidence\": 0.85}";
    }

    @Test
    void theTriagePromptHoldsTheSamePartsAsBefore() {
        assertEquals(sortedLines(triageBefore(QUESTION_A, "kubernetes, proxmox")),
                sortedLines(triage(QUESTION_A, List.of("kubernetes", "proxmox"), false)));
    }

    @Test
    void theTriagePromptsOfTwoQuestionsShareTheResumesAsTheirPrefix() {
        String shared = commonPrefix(triage(QUESTION_A, List.of("kubernetes"), false),
                triage(QUESTION_B, List.of("proxmox"), false));
        assertTrue(shared.contains("Available agent resumes:\n" + CATALOG));
        assertNoQuestion(shared);
    }

    @Test
    void aPreFilteredTriagePromptKeepsItsLabelWithTheResumes() {
        String prompt = triage(QUESTION_A, null, true);
        assertTrue(prompt.contains("Agent resumes (pre-selected by semantic relevance):\n" + CATALOG));
        assertTrue(prompt.contains("- Technologies: none"));
    }

    // --- conversation context ---

    private static final String PRIOR = "Q: prior question\nA: prior answer\n\n";

    private DiscussionOrchestrator.ThreadState threadWithHistory() {
        orchestrator.recordConversationTurn("c-1", "prior question", "prior answer", "t-0", false);
        var state = thread();
        state.conversationId = "c-1";
        return state;
    }

    @Test
    void theReasoningPromptPutsTheConversationAfterTheCatalogAndBeforeTheQuestion() {
        String context = "Previous conversation turns (for follow-up context):\n" + PRIOR;
        String prompt = orchestrator.buildReasoningSelectPrompt(QUESTION_A, CATALOG, threadWithHistory());
        assertTrue(prompt.indexOf(CATALOG) < prompt.indexOf(context));
        assertTrue(prompt.indexOf(context) < prompt.indexOf("User question: "));
        String before = context + reasoningBefore(QUESTION_A);
        assertEquals(sortedLines(before), sortedLines(prompt));
    }

    @Test
    void theTriagePromptPutsTheConversationAfterTheResumesAndBeforeTheQuestion() {
        String context = "Previous conversation:\n" + PRIOR;
        String prompt = orchestrator.buildTriagePrompt(QUESTION_A, List.of("kubernetes"), "wisdom of " + QUESTION_A,
                CATALOG, threadWithHistory(), false);
        assertTrue(prompt.indexOf(CATALOG) < prompt.indexOf(context));
        assertTrue(prompt.indexOf(context) < prompt.indexOf("User question: "));
        String before = triageBefore(QUESTION_A, "kubernetes");
        int at = before.indexOf("User question: ");
        assertEquals(sortedLines(before.substring(0, at) + context + before.substring(at)), sortedLines(prompt));
    }
}
