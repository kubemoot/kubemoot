package ai.kubemoot.agent.nats;

import ai.kubemoot.agent.nats.StoredResults.Fetched;
import ai.kubemoot.agent.nats.ThreadCatalog.Entry;
import org.junit.jupiter.api.Test;

import java.util.List;
import java.util.Map;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

/** What an agent produced in one thread, as the check reads it from the thread's stored results. */
class CatalogSourcesTest {

    private static final String PREFIX = "ns/crew/t1/";
    private static final String OTHER_PREFIX = "ns/crew/t2/";

    private static Entry entry(String prefix, String agent, int n, String tool, boolean error) {
        return new Entry(prefix + agent + "/" + String.format("%03d", n) + "-" + tool, agent, tool, "{}", -1, 100,
                "text/plain", error);
    }

    private static final Entry GPU_NODES = entry(PREFIX, "gpu", 1, "nodes_list", false);
    private static final Entry GPU_DOCS = entry(PREFIX, "gpu", 2, "docs_search", false);
    private static final Entry GPU_FAILED = entry(PREFIX, "gpu", 3, "nodes_get", true);
    private static final Entry PVE_VMS = entry(PREFIX, "pve", 1, "vms_list", false);
    private static final Entry PVE_DOCS = entry(PREFIX, "pve", 2, "docs_search", false);
    /** A call of the same agent in another thread: the catalog of this thread never holds it, but a test may offer it. */
    private static final Entry GPU_OTHER_THREAD = entry(OTHER_PREFIX, "gpu", 7, "nodes_list", false);

    private static final Map<String, String> FILES = Map.of(
            GPU_NODES.key(), "NAME  STATUS\nn1  Ready\n",
            GPU_DOCS.key(), "## Retrieved\nDocument: docs/gpu/install.md (https://example.org/r/blob/main/docs/gpu/install.md)\nchunk\n"
                    + "Document: https://example.org/guide\nchunk two\n",
            PVE_DOCS.key(), "Document: docs/pve/backup.md\nchunk\n");

    private static CatalogSources sources(Entry... calls) {
        return new CatalogSources(PREFIX, List.of(calls),
                (call, max) -> FILES.containsKey(call.key()) ? new Fetched(FILES.get(call.key()), false) : null,
                1000, () -> false);
    }

    @Test
    void aKeyTheAgentProducedResolvesRelativeOrWithTheThreadPrefix() {
        var s = sources(GPU_NODES, PVE_VMS);
        assertTrue(s.producedKey("gpu", "gpu/001-nodes_list"));
        assertTrue(s.producedKey("gpu", PREFIX + "gpu/001-nodes_list"));
    }

    @Test
    void anUnknownKeyAnotherAgentsKeyAndAnotherThreadsKeyDoNotResolve() {
        var s = sources(GPU_NODES, PVE_VMS, GPU_OTHER_THREAD);
        assertFalse(s.producedKey("gpu", "gpu/009-nodes_list"), "unknown");
        assertFalse(s.producedKey("gpu", "pve/001-vms_list"), "another agent's key");
        assertFalse(s.producedKey("pve", "gpu/001-nodes_list"), "this agent never made it");
        assertFalse(s.producedKey("gpu", OTHER_PREFIX + "gpu/001-nodes_list"), "another thread's full key");
        assertFalse(s.producedKey("gpu", "gpu/007-nodes_list"), "a call stored under another thread's prefix");
        assertFalse(s.producedKey("gpu", ""), "blank");
        assertFalse(s.producedKey("gpu", "../gpu/001-nodes_list"), "path tricks");
    }

    @Test
    void aFailedCallBacksNothing() {
        assertFalse(sources(GPU_FAILED).producedKey("gpu", "gpu/003-nodes_get"));
    }

    @Test
    void aDocumentLabelResolvesByLabelPathOrLinkWithOrWithoutTheWord() {
        var s = sources(GPU_NODES, GPU_DOCS, PVE_DOCS);
        assertTrue(s.givenLabel("gpu", "docs/gpu/install.md"));
        assertTrue(s.givenLabel("gpu", "Document: docs/gpu/install.md"));
        assertTrue(s.givenLabel("gpu", "https://example.org/r/blob/main/docs/gpu/install.md"));
        assertTrue(s.givenLabel("gpu", "docs/gpu/install.md (https://example.org/r/blob/main/docs/gpu/install.md)"));
        assertTrue(s.givenLabel("gpu", "https://example.org/guide"));
    }

    @Test
    void aDocumentLabelAnotherAgentWasGivenOrNobodyWasGivenDoesNotResolve() {
        var s = sources(GPU_NODES, GPU_DOCS, PVE_DOCS);
        assertFalse(s.givenLabel("gpu", "docs/pve/backup.md"), "given to pve, not gpu");
        assertFalse(s.givenLabel("gpu", "docs/never.md"));
        assertFalse(s.givenLabel("gpu", "Document:"), "blank");
        assertFalse(s.givenLabel("gpu", "install"), "a word of a label is not a label");
        assertFalse(s.givenLabel("gpu", "Ready"), "text of a result that is no label");
    }

    @Test
    void anUnreadableResultOrTimeUpGivesNoLabelsAndNoThrow() {
        var unreadable = new CatalogSources(PREFIX, List.of(GPU_DOCS), (call, max) -> null, 1000, () -> false);
        assertFalse(unreadable.givenLabel("gpu", "docs/gpu/install.md"));
        var late = new CatalogSources(PREFIX, List.of(GPU_DOCS), (call, max) -> new Fetched(FILES.get(call.key()), false),
                1000, () -> true);
        assertFalse(late.givenLabel("gpu", "docs/gpu/install.md"));
    }

    @Test
    void theResultsAreReadOncePerAgent() {
        int[] reads = {0};
        var s = new CatalogSources(PREFIX, List.of(GPU_DOCS), (call, max) -> {
            reads[0]++;
            return new Fetched(FILES.get(call.key()), false);
        }, 1000, () -> false);
        s.givenLabel("gpu", "a");
        s.givenLabel("gpu", "docs/gpu/install.md");
        assertEquals(1, reads[0]);
    }

    @Test
    void anEmptySourceResolvesNothing() {
        var s = new CatalogSources(StoredResults.Source.empty());
        assertFalse(s.producedKey("gpu", "gpu/001-nodes_list"));
        assertFalse(s.givenLabel("gpu", "docs/a.md"));
    }
}
