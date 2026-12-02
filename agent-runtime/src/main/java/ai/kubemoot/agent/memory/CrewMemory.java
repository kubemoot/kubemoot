package ai.kubemoot.agent.memory;

import ai.kubemoot.agent.requester.Principal;

/**
 * What a turn needs of crew memory: the facts to show the agent before it answers, and what to keep
 * of what it wrote. Two implementations stand behind it. {@link CrewMemoryClient} keeps facts in
 * NATS KV from this runtime; {@link StoreCrewMemory} keeps them in the Moot's store service. The
 * installer chooses with {@code kubemoot.memory.store.enabled}, off by default
 * ({@link CrewMemoryProducer}); a caller never knows which one it has.
 */
public interface CrewMemory {

    /**
     * The facts relevant to the question, formatted for the system prompt: the crew's, and, when the
     * principal is a verified person and the crew keeps facts about people, that person's own.
     * Empty when memory is off, empty or unreachable.
     */
    String recallForContext(String query, Principal principal);

    /**
     * Keeps the {@code REMEMBER:} and {@code REMEMBER_PERSON:} directives in text the agent itself
     * wrote, and returns how many were kept. {@code learnedInThread} is where they were learned (so
     * a conversation can take its facts away); the principal is the verified person of the turn. The
     * caller never passes tool output, and never takes the principal from the text.
     */
    int persistDirectives(String agentText, String learnedBy, String learnedInThread, Principal principal);

    /** The text without its directive lines, which are control, not content. */
    String stripDirectives(String response);
}
