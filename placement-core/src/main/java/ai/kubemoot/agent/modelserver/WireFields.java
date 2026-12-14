package ai.kubemoot.agent.modelserver;

/** The JSON field names the placement wire format and the ticket documents share. */
public final class WireFields {

    public static final String POLICY = "policy";
    public static final String FOOTPRINT_MIB = "footprintMiB";
    public static final String SERVER = "server";
    public static final String MODEL = "model";
    public static final String TICKET_ID = "ticketId";
    public static final String MODEL_NAME = "modelName";
    public static final String REASON = "reason";
    public static final String PREDICTED = "predicted";

    /** The refusal code of a call a Moot's budget stops, with the figures its body carries. */
    public static final String BUDGET_EXHAUSTED = "budget_exhausted";
    /** The dimension names a refusal carries. */
    public static final String TOKENS = "tokens";
    public static final String ACCELERATOR_SECONDS = "acceleratorSeconds";
    public static final String DIMENSION = "dimension";
    public static final String USED = "used";
    public static final String LIMIT = "limit";
    public static final String RESETS_AT = "resetsAt";
    /** The namespace and the model server's token counts a finished call reports. */
    public static final String NAMESPACE = "namespace";
    public static final String PROMPT_TOKENS = "promptTokens";
    public static final String COMPLETION_TOKENS = "completionTokens";

    private WireFields() {}
}
