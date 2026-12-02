package ai.kubemoot.agent.nats;

import io.nats.client.Message;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

import java.util.Optional;

/**
 * Where a message really came from, for the receivers of a crew's subjects.
 *
 * <p>NATS does not check a consumer's delivery subject against the permissions of the user who creates
 * the consumer. Any agent that may create a consumer on its own stream can therefore aim that stream's
 * messages at a subject another crew's agent listens on. The messages arrive with the acknowledgement
 * reply of the forger's stream, so a receiver can tell:</p>
 * <ul>
 *   <li>a JetStream push subscription or ordered consumer of a crew stream accepts only a message whose
 *   acknowledgement reply names that stream, read by position and never searched for (a consumer's name
 *   is chosen by whoever creates the consumer), and drops anything whose reply is not a well-formed
 *   acknowledgement;</li>
 *   <li>a plain (core) subscription of a crew subject accepts nothing that carries a {@code $JS.ACK.}
 *   reply: a core subscription never legitimately receives one.</li>
 * </ul>
 *
 * <p>The same rules as {@code ProvenanceStream}, {@code ProvenanceOK} and {@code CoreReplyOK} in the
 * operator's {@code pkg/mesh/permissions.go}, and the same test table. A drop is logged at info without
 * the message's content.</p>
 */
final class ProvenanceCheck {

    private static final Logger log = LoggerFactory.getLogger(ProvenanceCheck.class);

    private static final String ACK_PREFIX = "$JS.ACK.";
    /** {@code $JS.ACK.<stream>.<consumer>.<delivered>.<streamSeq>.<consumerSeq>.<timestamp>.<pending>}. */
    private static final int ACK_TOKENS_V1 = 9;
    /** With a domain and an account hash in front and one more trailing token. */
    private static final int ACK_TOKENS_V2 = 12;
    private static final int STREAM_POSITION_V1 = 2;
    private static final int STREAM_POSITION_V2 = 4;

    private ProvenanceCheck() {
    }

    /**
     * The stream a JetStream acknowledgement reply names, by position; empty when the reply is not a
     * well-formed acknowledgement.
     */
    static Optional<String> stream(String reply) {
        if (reply == null) {
            return Optional.empty();
        }
        String[] tokens = reply.split("\\.", -1);
        if (tokens.length < 2 || !"$JS".equals(tokens[0]) || !"ACK".equals(tokens[1])) {
            return Optional.empty();
        }
        int position = switch (tokens.length) {
            case ACK_TOKENS_V1 -> STREAM_POSITION_V1;
            case ACK_TOKENS_V2 -> STREAM_POSITION_V2;
            default -> -1;
        };
        return position < 0 || tokens[position].isEmpty() ? Optional.empty() : Optional.of(tokens[position]);
    }

    /** True when a message delivered to a consumer of {@code ownStream} with this reply came from that stream. */
    static boolean fromStream(String reply, String ownStream) {
        return stream(reply).filter(s -> s.equals(ownStream)).isPresent();
    }

    /** True when a message on a plain subscription may be trusted: its reply is no JetStream acknowledgement. */
    static boolean coreReplyOk(String reply) {
        return reply == null || !reply.startsWith(ACK_PREFIX);
    }

    /**
     * Whether a message delivered by a JetStream consumer of {@code ownStream} may be handled. A drop is
     * logged at info, naming the subscription and the stream the message claims, never its content.
     */
    static boolean acceptFromStream(Message msg, String ownStream, String receiver) {
        if (fromStream(msg.getReplyTo(), ownStream)) {
            return true;
        }
        log.info("{}: dropped a message on {} that did not come from {} (its reply names {})", receiver,
                msg.getSubject(), ownStream, stream(msg.getReplyTo()).orElse("no acknowledgement"));
        return false;
    }

    /** Whether a message on a plain subscription may be handled; a drop is logged at info without content. */
    static boolean acceptCore(Message msg, String receiver) {
        if (coreReplyOk(msg.getReplyTo())) {
            return true;
        }
        log.info("{}: dropped a message on {} that carries a JetStream acknowledgement reply, which a plain "
                + "subscription never receives from its own crew ({} bytes, content not logged)", receiver,
                msg.getSubject(), msg.getData() == null ? 0 : msg.getData().length);
        return false;
    }
}
