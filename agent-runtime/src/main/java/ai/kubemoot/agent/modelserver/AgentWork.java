package ai.kubemoot.agent.modelserver;

import java.util.List;
import java.util.Locale;

/**
 * The kind of work a model call does, in one word from a small shared vocabulary. It
 * describes the agent's work, never a model: crews declare it, and it is recorded on
 * every placed call so quality can be measured per kind of work.
 *
 * <p>The runtime resolves it, because only it sees the agent's discuss role and the
 * call's kind together at call time. An agent's declared word ({@code Agent.spec.work},
 * {@code KUBEMOOT_WORK}) wins for its own turns. With none, the word comes from the role
 * and the phase it implies: the coordinator composes the answer ({@value #ANSWER}), an
 * analyst acts only in the review phase ({@value #REVIEW}), any other agent works in the
 * evaluation phase ({@value #GATHER}). A triage call is {@value #TRIAGE} for every agent,
 * whatever it declared.</p>
 */
public final class AgentWork {

    public static final String GATHER = "gather";
    public static final String CALCULATE = "calculate";
    public static final String REVIEW = "review";
    public static final String ANSWER = "answer";
    public static final String TRIAGE = "triage";

    /** Every word the vocabulary has, as the Agent CRD's enum lists them. */
    public static final List<String> WORDS = List.of(GATHER, CALCULATE, REVIEW, ANSWER, TRIAGE);

    private static final String ROLE_COORDINATOR = "coordinator";
    private static final String ROLE_ANALYST = "analyst";

    private AgentWork() {}

    /**
     * The work of one call. {@code declared} is the agent's own word (null or blank when
     * none; a word outside the vocabulary is ignored, since the operator refuses it at
     * admission); {@code role} its discuss role; {@code coordinator} whether it drives
     * the phases; {@code triageCall} whether this call decides if it takes part.
     */
    public static String effective(String declared, String role, boolean coordinator, boolean triageCall) {
        if (triageCall) {
            return TRIAGE;
        }
        String word = declared == null ? "" : declared.trim().toLowerCase(Locale.ROOT);
        if (WORDS.contains(word)) {
            return word;
        }
        return derived(role, coordinator);
    }

    /** The word for an agent that declares none, from its role (which fixes its phase). */
    static String derived(String role, boolean coordinator) {
        if (coordinator || ROLE_COORDINATOR.equals(role)) {
            return ANSWER;
        }
        return ROLE_ANALYST.equals(role) ? REVIEW : GATHER;
    }
}
