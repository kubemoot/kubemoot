package kubemoot.ai.mcpgateway.authz;

import org.junit.jupiter.api.Test;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertNull;
import static org.junit.jupiter.api.Assertions.assertTrue;

/** One reading of the bearer header for every place that reads it. */
class BearerTokenTest {

    @Test
    void theTokenIsReadWithoutSurroundingSpaceWhateverTheSchemesCase() {
        assertEquals("abc", BearerToken.from("Bearer abc"));
        assertEquals("abc", BearerToken.from("bEaReR \u2003abc \t"));
    }

    @Test
    void aHeaderThatCarriesNoTokenGivesNone() {
        for (String header : new String[] {null, "", "Bearer", "Bearer ", "Bearer    ", "Basic abc"}) {
            assertNull(BearerToken.from(header), header);
        }
    }

    @Test
    void aTokenMatchesOnlyItsOwnDigest() {
        byte[] digest = BearerToken.digest("abc");
        assertTrue(BearerToken.matches(digest, "abc"));
        assertFalse(BearerToken.matches(digest, "abd"));
        assertFalse(BearerToken.matches(digest, null));
        assertFalse(BearerToken.matches(null, "abc"));
    }
}
