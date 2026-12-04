package ai.kubemoot.indexer;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

import java.io.IOException;
import java.nio.file.Files;
import java.nio.file.Path;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;

class TerminationReasonTest {

    @Test
    void theReasonIsTheRootCauseWithWhatTheIndexerWasDoing() {
        Throwable failure = new IllegalStateException("Error creating bean 'pgVectorStore'",
            new RuntimeException("StatementCallback; bad SQL grammar",
                new java.sql.SQLException("ERROR: permission denied for database vectors")));

        String reason = TerminationReason.of(failure);

        assertEquals("Error creating bean 'pgVectorStore' - SQLException: ERROR: permission denied for database vectors", reason);
    }

    @Test
    void aFailureWithNoCauseIsItsOwnReason() {
        assertEquals("IllegalArgumentException: KUBEMOOT_MCP_SERVER_URL is required",
            TerminationReason.of(new IllegalArgumentException("KUBEMOOT_MCP_SERVER_URL is required")));
        assertEquals("NullPointerException", TerminationReason.of(new NullPointerException()));
    }

    @Test
    void theReasonIsOneShortLine() {
        String reason = TerminationReason.of(new RuntimeException("first line\n\tsecond   line\n" + "x".repeat(2000)));

        assertFalse(reason.contains("\n"));
        assertTrue(reason.startsWith("RuntimeException: first line second line"));
        assertEquals(TerminationReason.MAX_LENGTH + 3, reason.length());
    }

    @Test
    void writesTheReasonToTheTerminationLogAndReplacesWhatWasThere(@TempDir Path dir) throws IOException {
        Path log = dir.resolve("termination-log");
        Files.writeString(log, "old content that must not survive");

        TerminationReason.write(new RuntimeException("boom"), log);

        assertEquals("RuntimeException: boom", Files.readString(log));
    }

    @Test
    void credentialsInAUrlNeverReachTheReason() {
        Throwable failure = new IllegalStateException("Failed to list the tools of https://bob:hunter2@tools.example/x",
            new RuntimeException("connect to http://alice:pw@10.0.0.1:8080 refused"));

        String reason = TerminationReason.of(failure);

        assertFalse(reason.contains("hunter2") || reason.contains("pw@"), reason);
        assertTrue(reason.contains("https://***@tools.example/x") && reason.contains("http://***@10.0.0.1:8080"), reason);
    }

    @Test
    void aTerminationLogThatCannotBeWrittenDoesNotHideTheFailure(@TempDir Path dir) {
        TerminationReason.write(new RuntimeException("boom"), dir.resolve("no-such-dir").resolve("termination-log"));
    }
}
