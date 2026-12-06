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
 * analyst acts only in the review phase and fact-checks ({@value #FACT_CHECK}), any other
 * agent works in the evaluation phase ({@value #GATHER}). A triage call is {@value #TRIAGE}
 * for every agent, whatever it declared.</p>
 *
 * <p>The Agent CRD and the bus schema also list {@code review}, the old word for fact-check,
 * for one release; it is read as {@value #FACT_CHECK} and is not part of {@link #WORDS}.</p>
 */
public final class AgentWork {

    public static final String GATHER = "gather";
    public static final String CALCULATE = "calculate";
    public static final String FACT_CHECK = "fact-check";
    /** The old word for fact-check, read as fact-check for one release. */
    static final String LEGACY_REVIEW = "review";
    public static final String ANSWER = "answer";
    public static final String TRIAGE = "triage";

    /** Every word the vocabulary has, as the Agent CRD's enum lists them. */
    public static final List<String> WORDS = List.of(GATHER, CALCULATE, FACT_CHECK, ANSWER, TRIAGE);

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
        if (LEGACY_REVIEW.equals(word)) {
            word = FACT_CHECK;
        }
        if (WORDS.contains(word)) {
            return word;
        }
        return derived(role, coordinator);
    }

    /**
     * Whether the work is to gather or calculate, so its finding rests on a call it made. A reviewer
     * (fact-check) shows its evidence as the working inline in its review message, and the other work
     * (answer, triage) rests on no call, so none of them is held to the absence of a call.
     */
    public static boolean restsOnCalls(String work) {
        return GATHER.equals(work) || CALCULATE.equals(work);
    }

    /** The word for an agent that declares none, from its role (which fixes its phase). */
    static String derived(String role, boolean coordinator) {
        if (coordinator || ROLE_COORDINATOR.equals(role)) {
            return ANSWER;
        }
        return ROLE_ANALYST.equals(role) ? FACT_CHECK : GATHER;
    }
}
