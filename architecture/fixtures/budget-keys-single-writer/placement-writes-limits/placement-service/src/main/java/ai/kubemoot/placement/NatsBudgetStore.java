package ai.kubemoot.placement;

import io.nats.client.Connection;
import io.nats.client.JetStreamApiException;
import io.nats.client.KeyValue;
import io.nats.client.api.KeyValueEntry;

import java.io.IOException;
import java.util.Optional;

/**
 * {@link BudgetStore} over the cluster's {@code kubemoot_moot_budget} bucket. The placement service holds
 * read and write on it: it reads the operator's limits and is the only writer of the use.
 */
final class NatsBudgetStore implements BudgetStore {

    private static final String MOOT_BUDGET_BUCKET = "kubemoot_moot_budget";
    /** The JetStream error code of a write whose expected revision no longer matches. */
    private static final int WRONG_LAST_SEQUENCE = 10071;

    private final KeyValue kv;

    NatsBudgetStore(Connection connection) throws IOException {
        this.kv = connection.keyValue(MOOT_BUDGET_BUCKET);
    }

    @Override
    public Optional<Entry> get(String key) throws IOException {
        try {
            KeyValueEntry entry = kv.get(key);
            return entry == null || entry.getValue() == null
                    ? Optional.empty() : Optional.of(new Entry(entry.getValue(), entry.getRevision()));
        } catch (JetStreamApiException e) {
            throw new IOException(e.getMessage(), e);
        }
    }

    @Override
    public boolean create(String key, byte[] value) throws IOException {
        try {
            kv.create(key, value);
            return true;
        } catch (JetStreamApiException e) {
            return lost(e);
        }
    }

    @Override
    public boolean update(String key, byte[] value, long revision) throws IOException {
        try {
            kv.update(key, value, revision);
            return true;
        } catch (JetStreamApiException e) {
            return lost(e);
        }
    }

    private static boolean lost(JetStreamApiException e) throws IOException {
        if (e.getApiErrorCode() == WRONG_LAST_SEQUENCE) {
            return false;
        }
        throw new IOException(e.getMessage(), e);
    }
}

// limits written by the placement service
final class LimitsWriter {
    void write(KeyValue kv, String namespace, byte[] value) throws Exception {
        kv.create(namespace + ".limits", value);
    }
}
