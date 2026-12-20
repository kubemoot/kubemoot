package ai.kubemoot.placement;

import java.io.IOException;
import java.util.Arrays;
import java.util.Optional;

/**
 * The Moot budget bucket as the meter uses it: a read that carries the entry's revision, and the two
 * compare-and-set writes. A write that lost to another writer returns false; nothing else returns false.
 */
interface BudgetStore {

    /** One entry: its value and the revision a compare-and-set names. */
    record Entry(byte[] value, long revision) {
        @Override
        public boolean equals(Object other) {
            return other instanceof Entry e && revision == e.revision && Arrays.equals(value, e.value);
        }

        @Override
        public int hashCode() {
            return 31 * Long.hashCode(revision) + Arrays.hashCode(value);
        }

        @Override
        public String toString() {
            return "Entry[value=" + Arrays.toString(value) + ", revision=" + revision + "]";
        }
    }

    /** The entry under {@code key}, or empty when none is held. */
    Optional<Entry> get(String key) throws IOException;

    /** Writes {@code value} when {@code key} holds nothing; false when another writer created it first. */
    boolean create(String key, byte[] value) throws IOException;

    /** Writes {@code value} when {@code key} is still at {@code revision}; false when it moved. */
    boolean update(String key, byte[] value, long revision) throws IOException;
}
