package ai.kubemoot.placement;

import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;

import java.nio.file.Files;
import java.nio.file.Path;
import java.time.Duration;
import java.util.Map;
import java.util.Optional;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertNotNull;
import static org.junit.jupiter.api.Assertions.assertNull;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;

/** The service connects as its own user with its own reply prefix, the way every Kubemoot component does. */
class NatsConnectionOptionsTest {

    private static ServiceSettings settings(Optional<String> user, Optional<String> password) {
        return new ServiceSettings(Optional.of("nats://nats:4222"), user, password, "pod-a",
                Duration.ofSeconds(15), Duration.ofMinutes(10), "algorithm");
    }

    @Test
    void theCredsFileAndTheInboxPrefixComeFromTheEnvironment(@TempDir Path dir) throws Exception {
        Path creds = dir.resolve("placement.creds");
        Files.writeString(creds, "-----BEGIN NATS USER JWT-----\nx\n------END NATS USER JWT------\n");
        var env = Map.of("NATS_CREDS_FILE", creds.toString(), "NATS_INBOX_PREFIX", "_INBOX._placement");

        var options = NatsConnection.connectionOptions(settings(Optional.empty(), Optional.empty()), env::get);

        assertEquals("_INBOX._placement.", options.getInboxPrefix());
        assertNotNull(options.getAuthHandler());
        assertEquals("placement-pod-a", options.getConnectionName());
        assertEquals(-1, options.getMaxReconnect());
    }

    @Test
    void theServicesOwnUserAndPasswordTakeTheCredentialsPlaceButKeepThePrefix() {
        var env = Map.of("NATS_INBOX_PREFIX", "_INBOX._placement");

        var options = NatsConnection.connectionOptions(settings(Optional.of("svc"), Optional.of("pw")), env::get);

        assertEquals("svc", options.getUsername());
        assertEquals("_INBOX._placement.", options.getInboxPrefix());
    }

    @Test
    void withNothingSetTheDefaultsHold() {
        var options = NatsConnection.connectionOptions(settings(Optional.empty(), Optional.empty()), n -> null);

        assertEquals("_INBOX.", options.getInboxPrefix());
        assertNull(options.getAuthHandler());
    }

    @Test
    void aMissingCredsFileFailsNamingTheVariable() {
        var e = assertThrows(IllegalArgumentException.class, () -> NatsConnection.connectionOptions(
                settings(Optional.empty(), Optional.empty()), Map.of("NATS_CREDS_FILE", "/no/such.creds")::get));
        assertTrue(e.getMessage().contains("NATS_CREDS_FILE"), e.getMessage());
    }
}
