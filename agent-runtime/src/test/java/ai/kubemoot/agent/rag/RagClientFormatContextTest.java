package ai.kubemoot.agent.rag;

import ai.kubemoot.agent.rag.RagClient.RagResult;
import org.junit.jupiter.api.Test;

import java.util.List;
import java.util.Map;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;

/** The retrieved-context section of the prompt: one label line per chunk, today's shape without metadata. */
class RagClientFormatContextTest {

    private static final Map<String, Object> GIT = Map.of(
            "file_path", "website/docs/a.md", "repo_url", "https://github.com/o/website",
            "repo_path", "docs/a.md", "ref", "main");

    @Test
    void noResultsGiveNoSection() {
        assertEquals("", RagClient.formatContext(List.of()));
    }

    @Test
    void chunksWithoutMetadataKeepTodaysShape() {
        String context = RagClient.formatContext(List.of(
                new RagResult("kubectl", "first", 0.9, Map.of()),
                new RagResult("kubectl", "second", 0.8, Map.of())));
        assertEquals("## Retrieved Context\n\n### From: kubectl\n\nfirst\n\nsecond\n\n", context);
    }

    @Test
    void aChunkWithFullMetadataIsLabelledWithItsDocumentAndLink() {
        String context = RagClient.formatContext(List.of(new RagResult("website", "body", 0.9, GIT)));
        assertEquals("## Retrieved Context\n\n### From: website\n\n"
                + "Document: website/docs/a.md (https://github.com/o/website/blob/main/docs/a.md)\nbody\n\n", context);
    }

    @Test
    void aChunkWithPartialMetadataGetsWhatItHas() {
        String context = RagClient.formatContext(List.of(
                new RagResult("manual", "text", 0.5, Map.of("file_path", "manual/ch1.md"))));
        assertEquals("## Retrieved Context\n\n### From: manual\n\nDocument: manual/ch1.md\ntext\n\n", context);
    }

    @Test
    void mixedSourcesEachGetTheirOwnHeadingAndLabelsPerChunk() {
        String context = RagClient.formatContext(List.of(
                new RagResult("website", "one", 0.9, GIT),
                new RagResult("website", "two", 0.8, Map.of()),
                new RagResult("site", "three", 0.7, Map.of("file_path", "https://x.org/p"))));
        assertEquals("## Retrieved Context\n\n### From: website\n\n"
                + "Document: website/docs/a.md (https://github.com/o/website/blob/main/docs/a.md)\none\n\n"
                + "two\n\n"
                + "### From: site\n\nDocument: https://x.org/p\nthree\n\n", context);
    }

    @Test
    void aVeryLongPathStaysOnOneLine() {
        String path = "d/".repeat(500) + "end.md";
        String context = RagClient.formatContext(List.of(new RagResult("s", "c", 0.1, Map.of("file_path", path))));
        String[] lines = context.split("\n");
        assertEquals("c", lines[lines.length - 1]);
        assertTrue(lines[lines.length - 2].length() < 200);
    }
}
