package ai.kubemoot.placement;

import io.nats.client.Connection;
import io.nats.client.JetStreamApiException;
import io.nats.client.KeyValue;
import io.nats.client.api.KeyValueEntry;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Tag;
import org.junit.jupiter.api.Test;

import java.io.IOException;
import java.nio.charset.StandardCharsets;

import static org.junit.jupiter.api.Assertions.assertArrayEquals;
import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.ArgumentMatchers.anyLong;
import static org.mockito.ArgumentMatchers.eq;
import static org.mockito.Mockito.doThrow;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.when;

/** How the NATS-backed budget store reads a JetStream answer: a lost compare-and-set is false, anything else throws. */
@Tag("short")
class NatsBudgetStoreTest {

    private static final int WRONG_LAST_SEQUENCE = 10071;
    private static final int OTHER_ERROR = 10059;
    private static final byte[] VALUE = "{}".getBytes(StandardCharsets.UTF_8);

    private KeyValue kv;
    private NatsBudgetStore store;

    @BeforeEach
    void setUp() throws Exception {
        Connection connection = mock(Connection.class);
        kv = mock(KeyValue.class);
        when(connection.keyValue("kubemoot_moot_budget")).thenReturn(kv);
        store = new NatsBudgetStore(connection);
    }

    private static JetStreamApiException failure(int code) {
        JetStreamApiException e = mock(JetStreamApiException.class);
        when(e.getApiErrorCode()).thenReturn(code);
        when(e.getMessage()).thenReturn("jetstream error " + code);
        return e;
    }

    @Test
    void aHeldEntryIsReadWithItsRevision() throws Exception {
        KeyValueEntry entry = mock(KeyValueEntry.class);
        when(entry.getValue()).thenReturn(VALUE);
        when(entry.getRevision()).thenReturn(7L);
        when(kv.get("ns.used")).thenReturn(entry);

        BudgetStore.Entry read = store.get("ns.used").orElseThrow();

        assertArrayEquals(VALUE, read.value());
        assertEquals(7L, read.revision());
    }

    @Test
    void aMissingOrDeletedKeyReadsAsEmpty() throws Exception {
        when(kv.get("absent")).thenReturn(null);
        KeyValueEntry deleted = mock(KeyValueEntry.class);
        when(deleted.getValue()).thenReturn(null);
        when(kv.get("deleted")).thenReturn(deleted);

        assertTrue(store.get("absent").isEmpty());
        assertTrue(store.get("deleted").isEmpty());
    }

    @Test
    void aReadThatFailsThrowsAnIoException() throws Exception {
        JetStreamApiException failed = failure(OTHER_ERROR);
        when(kv.get("ns.used")).thenThrow(failed);

        assertThrows(IOException.class, () -> store.get("ns.used"));
    }

    @Test
    void aWriteThatLandsIsTrue() throws Exception {
        assertTrue(store.create("ns.used", VALUE));
        assertTrue(store.update("ns.used", VALUE, 3L));
    }

    @Test
    void aCreateOrUpdateThatLostTheRaceIsFalse() throws Exception {
        JetStreamApiException lost = failure(WRONG_LAST_SEQUENCE);
        doThrow(lost).when(kv).create(eq("ns.used"), any(byte[].class));
        doThrow(lost).when(kv).update(eq("ns.used"), any(byte[].class), anyLong());

        assertFalse(store.create("ns.used", VALUE));
        assertFalse(store.update("ns.used", VALUE, 3L));
    }

    @Test
    void anyOtherWriteErrorThrows() throws Exception {
        JetStreamApiException failed = failure(OTHER_ERROR);
        doThrow(failed).when(kv).create(eq("ns.used"), any(byte[].class));
        doThrow(failed).when(kv).update(eq("ns.used"), any(byte[].class), anyLong());

        assertThrows(IOException.class, () -> store.create("ns.used", VALUE));
        assertThrows(IOException.class, () -> store.update("ns.used", VALUE, 3L));
    }
}
