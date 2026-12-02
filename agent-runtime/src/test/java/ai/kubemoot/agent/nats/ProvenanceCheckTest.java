package ai.kubemoot.agent.nats;

import io.nats.client.Message;
import org.junit.jupiter.api.Test;

import java.util.LinkedHashMap;
import java.util.Map;
import java.util.Optional;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.when;

/** The same table as TestProvenance in the operator's pkg/mesh/permissions_test.go. */
class ProvenanceCheckTest {

    private static final String OWN = "KUBEMOOT_DISCUSS_alpha";

    private static Map<String, Boolean> table() {
        Map<String, Boolean> t = new LinkedHashMap<>();
        t.put("$JS.ACK.KUBEMOOT_DISCUSS_alpha.sidecar-team-alpha-scout.1.5.5.1796.0", true);
        t.put("$JS.ACK.KUBEMOOT_DISCUSS_bravo.forger.1.1.1.1796.0", false);
        t.put("$JS.ACK.KUBEMOOT_DISCUSS_alphax.c.1.1.1.1.0", false);
        t.put("$JS.ACK.dom.hash.KUBEMOOT_DISCUSS_alpha.c.1.1.1.1.0.5", true);
        t.put("$JS.ACK.dom.hash.KUBEMOOT_DISCUSS_bravo.c.1.1.1.1.0.5", false);
        // A consumer named like our stream.
        t.put("$JS.ACK.KUBEMOOT_DISCUSS_bravo.KUBEMOOT_DISCUSS_alpha.1.1.1.1.0", false);
        t.put("$JS.ACK.KUBEMOOT_DISCUSS_bravo.c.KUBEMOOT_DISCUSS_alpha.1.1.1.1796.0", false);
        // Not a well-formed acknowledgement.
        t.put("$JS.ACK.KUBEMOOT_DISCUSS_alpha.c.1", false);
        t.put("$JS.ACK.", false);
        t.put("", false);
        t.put("_INBOX.x.y", false);
        return t;
    }

    @Test
    void aMessageIsFromTheOwnStreamOnlyWhenItsAckReplyNamesItByPosition() {
        table().forEach((reply, want) ->
                assertEquals(want, ProvenanceCheck.fromStream(reply, OWN), "fromStream(" + reply + ")"));
    }

    @Test
    void aMissingReplyIsNotFromAStream() {
        assertFalse(ProvenanceCheck.fromStream(null, OWN));
        assertEquals(Optional.empty(), ProvenanceCheck.stream(null));
    }

    @Test
    void theStreamIsReadByPositionInBothAckShapes() {
        assertEquals(Optional.of("S"), ProvenanceCheck.stream("$JS.ACK.S.c.1.2.3.4.5"));
        assertEquals(Optional.of("S"), ProvenanceCheck.stream("$JS.ACK.dom.hash.S.c.1.2.3.4.5.6"));
        assertEquals(Optional.empty(), ProvenanceCheck.stream("$JS.ACK..c.1.2.3.4.5"), "an empty stream token");
        assertEquals(Optional.empty(), ProvenanceCheck.stream("$JS.ACK.S.c.1.2.3.4.5.6"), "ten tokens");
        assertEquals(Optional.empty(), ProvenanceCheck.stream("$KV.ACK.S.c.1.2.3.4.5"), "not an ack subject");
    }

    @Test
    void aPlainSubscriptionAcceptsOnlyAReplyThatIsNoJetStreamAck() {
        assertFalse(ProvenanceCheck.coreReplyOk("$JS.ACK.KUBEMOOT_DISCUSS_alpha.c.1.1.1.1.0"));
        assertFalse(ProvenanceCheck.coreReplyOk("$JS.ACK.anything"));
        assertTrue(ProvenanceCheck.coreReplyOk("_INBOX.a.b"));
        assertTrue(ProvenanceCheck.coreReplyOk(""));
        assertTrue(ProvenanceCheck.coreReplyOk(null));
    }

    private static Message withReply(String reply) {
        var msg = mock(Message.class);
        when(msg.getReplyTo()).thenReturn(reply);
        when(msg.getSubject()).thenReturn("kubemoot.discuss.team.alpha.broadcast.t1");
        when(msg.getData()).thenReturn("secret content".getBytes());
        return msg;
    }

    @Test
    void theMessageHelpersApplyTheSameRules() {
        assertTrue(ProvenanceCheck.acceptFromStream(withReply("$JS.ACK." + OWN + ".c.1.1.1.1.0"), OWN, "test"));
        assertFalse(ProvenanceCheck.acceptFromStream(withReply("$JS.ACK.KUBEMOOT_DISCUSS_bravo.c.1.1.1.1.0"), OWN, "test"));
        assertFalse(ProvenanceCheck.acceptFromStream(withReply(null), OWN, "test"));
        assertTrue(ProvenanceCheck.acceptCore(withReply(null), "test"));
        assertFalse(ProvenanceCheck.acceptCore(withReply("$JS.ACK." + OWN + ".c.1.1.1.1.0"), "test"));
    }
}
