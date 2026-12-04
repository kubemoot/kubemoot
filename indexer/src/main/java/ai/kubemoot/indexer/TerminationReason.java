package ai.kubemoot.indexer;

import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.nio.file.StandardOpenOption;

/**
 * Says why the indexer failed, in the one place Kubernetes reads it: the container's termination
 * message file. The operator puts that line on the RAGSource. Without it Kubernetes falls back to the
 * last lines of the log, and the JVM's own exit output (native memory tracking) is the last thing in
 * the log, which says nothing about the cause.
 */
final class TerminationReason {

    /** Where Kubernetes reads a container's termination message from. */
    static final Path DEFAULT_PATH = Path.of("/dev/termination-log");

    /** Kubernetes keeps 4096 bytes of a termination message; a reason is one short line. */
    static final int MAX_LENGTH = 500;

    private TerminationReason() {
    }

    /** The reason for a failure: the root cause, as {@code ExceptionName: message} on one line. */
    static String of(Throwable failure) {
        Throwable root = failure;
        while (root.getCause() != null && root.getCause() != root) {
            root = root.getCause();
        }
        String message = root.getMessage() == null ? "" : redact(root.getMessage().strip().replaceAll("\\s+", " "));
        String line = message.isEmpty() ? root.getClass().getSimpleName() : root.getClass().getSimpleName() + ": " + message;
        // The failure that was thrown says what the indexer was doing when it met the root cause.
        if (root != failure && failure.getMessage() != null && !failure.getMessage().isBlank()) {
            line = redact(failure.getMessage().strip().replaceAll("\\s+", " ")) + " - " + line;
        }
        return line.length() <= MAX_LENGTH ? line : line.substring(0, MAX_LENGTH) + "...";
    }

    /** The text without credentials: the userinfo of a URL (user:password@host) is a secret, and this line goes on the RAGSource. */
    static String redact(String text) {
        return text.replaceAll("(?i)(\\w[\\w+.-]*://)[^/@\\s]+@", "$1***@");
    }

    /** Writes the reason to the termination message file. A file that cannot be written changes nothing: the failure goes on. */
    static void write(Throwable failure, Path path) {
        try {
            Files.writeString(path, of(failure), StandardCharsets.UTF_8, StandardOpenOption.CREATE, StandardOpenOption.TRUNCATE_EXISTING,
                StandardOpenOption.WRITE);
        } catch (IOException | RuntimeException ignored) {
            // The log still has the stack trace.
        }
    }
}
