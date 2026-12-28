package ai.kubemoot.agent.chat;

/**
 * Thrown by the tool loop when the discussion its turn belongs to has ended: a person stopped it, or
 * the coordinator closed it. Nobody waits for the turn's result, so no further model or tool call is
 * made. It is not a failure of the agent, the tool or the model server, and no signal reports it.
 */
public final class TurnStoppedException extends RuntimeException {

    public TurnStoppedException() {
        super("the discussion ended while the turn ran");
    }
}
