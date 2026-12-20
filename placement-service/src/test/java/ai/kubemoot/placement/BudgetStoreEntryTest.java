package ai.kubemoot.placement;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertNotEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;

import ai.kubemoot.placement.BudgetStore.Entry;
import org.junit.jupiter.api.Test;

/** An entry is equal to another that holds the same bytes at the same revision, not the same array object. */
class BudgetStoreEntryTest {

    @Test
    void entriesWithTheSameContentAreEqual() {
        Entry a = new Entry(new byte[] {1, 2, 3}, 7);
        Entry b = new Entry(new byte[] {1, 2, 3}, 7);
        assertEquals(a, b);
        assertEquals(a.hashCode(), b.hashCode());
    }

    @Test
    void entriesThatDifferInBytesOrRevisionAreNotEqual() {
        Entry a = new Entry(new byte[] {1, 2, 3}, 7);
        assertNotEquals(a, new Entry(new byte[] {1, 2, 4}, 7));
        assertNotEquals(a, new Entry(new byte[] {1, 2, 3}, 8));
        assertNotEquals(a, "not an entry");
    }

    @Test
    void theTextShowsTheBytesAndTheRevision() {
        assertTrue(new Entry(new byte[] {1, 2}, 5).toString().contains("[1, 2]"));
        assertTrue(new Entry(new byte[] {1, 2}, 5).toString().contains("revision=5"));
    }
}
