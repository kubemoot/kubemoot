package ai.kubemoot.agent.nats;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertNull;
import static org.junit.jupiter.api.Assertions.assertTimeoutPreemptively;
import static org.junit.jupiter.api.Assertions.assertTrue;

import ai.kubemoot.agent.nats.StoredResults.Fetched;
import ai.kubemoot.agent.nats.ThreadCatalog.Entry;
import java.time.Duration;
import java.util.List;
import org.junit.jupiter.api.Test;

/** A result's Document labels are scanned line by line: a result is untrusted text and may be long. */
class CatalogLabelScanTest {

    private static final String PREFIX = "ns/crew/t1/";

    private static CatalogSources over(String result) {
        Entry call = new Entry(PREFIX + "gpu/001-docs_search", "gpu", "docs_search", "{}", -1, 100, "text/plain", false);
        return new CatalogSources(PREFIX, List.of(call), (c, max) -> new Fetched(result, false), 10_000_000, () -> false);
    }

    @Test
    void aLabelLineMayStartWithQuoteAndListMarkers() {
        assertEquals("docs/a.md", CatalogSources.labelBody("Document: docs/a.md"));
        assertEquals("docs/a.md", CatalogSources.labelBody(" \t> * - Document:\t docs/a.md \t"));
        assertEquals("a b", CatalogSources.labelBody("Document:a b"));
    }

    @Test
    void aLineThatIsNoLabelHasNoBody() {
        assertNull(CatalogSources.labelBody("see Document: docs/a.md"));
        assertNull(CatalogSources.labelBody("Document:"));
        assertNull(CatalogSources.labelBody("Document:   \t"));
        assertNull(CatalogSources.labelBody("document: docs/a.md"));
    }

    @Test
    void aLabelResolvesByWholeLabelPathAndLink() {
        var s = over("x\nDocument: docs/a.md (https://e.org/a)\nDocument: plain (not closed\nDocument: p ( q)\n");
        assertTrue(s.givenLabel("gpu", "docs/a.md (https://e.org/a)"));
        assertTrue(s.givenLabel("gpu", "docs/a.md"));
        assertTrue(s.givenLabel("gpu", "https://e.org/a"));
        assertTrue(s.givenLabel("gpu", "plain (not closed"));
        assertFalse(s.givenLabel("gpu", "plain"), "no closing parenthesis, so no link");
        assertFalse(s.givenLabel("gpu", "p"), "a link starting with a blank is no link");
    }

    @Test
    void longNearMatchingResultsAreReadQuickly() {
        String openers = "Document: a" + " (".repeat(150_000);
        String blanks = "Document:" + " \t".repeat(150_000) + "x";
        String lead = " >".repeat(150_000) + "Document";
        assertTimeoutPreemptively(Duration.ofSeconds(2), () -> {
            over(openers + "\n" + blanks + "\n" + lead).givenLabel("gpu", "nothing");
            assertNull(CatalogSources.labelBody(lead));
            assertNull(CatalogSources.labelBody(" ".repeat(300_000)));
        });
    }
}
