package ai.kubemoot.agent.nats;

/** Keys of the metadata object that rides on a discussion message, shared by whoever writes or reads it. */
final class MetaKeys {

    static final String LAST_ERROR = "lastError";
    static final String FAILURE_TYPE = "failureType";
    static final String GAP_TYPE = "gapType";
    /** The gapType wire value of a gap the agents caused themselves; the name of {@code GapType.GATHER_GAP}. */
    static final String GAP_GATHER = "GATHER_GAP";

    private MetaKeys() {
    }
}
