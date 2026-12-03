package ai.kubemoot.agent.nats;

import io.nats.client.NKey;
import io.nats.client.Options;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;

import java.nio.file.Files;
import java.nio.file.Path;
import java.security.SecureRandom;
import java.util.Map;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;

class NatsConnectionSettingsTest {

    private static final String URL = "nats://nats:4222";

    private static NatsConnectionSettings of(Map<String, String> env) {
        return NatsConnectionSettings.fromEnvironment(env::get);
    }

    private static Options.Builder builder() {
        return new Options.Builder().server(URL);
    }

    @Test
    void readsEveryNameAndTreatsBlankAsAbsent() {
        var s = of(Map.of("NATS_URL", " tls://nats:4222 ", "NATS_CA_FILE", "/ca.crt",
                "NATS_CLIENT_CERT_FILE", "/c.crt", "NATS_CLIENT_KEY_FILE", "/c.key",
                "NATS_CREDS_FILE", "  ", "NATS_USER", "", "NATS_TOKEN", " "));
        assertEquals("tls://nats:4222", s.url());
        assertEquals("/ca.crt", s.caFile());
        assertEquals("/c.crt", s.clientCertFile());
        assertEquals("/c.key", s.clientKeyFile());
        assertEquals("", s.credsFile());
        assertEquals("", s.user());
        assertEquals("", s.token());
        assertTrue(s.hasOptions());
    }

    @Test
    void nothingSetIsAPlainAnonymousConnection() {
        var s = of(Map.of());
        assertFalse(s.hasOptions());
        assertEquals("no TLS options, anonymous", s.describe());
        Options options = s.configure(builder()).build();
        assertEquals(null, options.getSslContext());
        assertEquals(null, options.getUsername());
    }

    @Test
    void contradictionsAreRefusedNamingTheVariables() {
        for (Map<String, String> env : new Map[] {
                Map.of("NATS_CLIENT_CERT_FILE", "/c"),
                Map.of("NATS_CLIENT_KEY_FILE", "/k"),
                Map.of("NATS_USER", "u"),
                Map.of("NATS_PASSWORD", "p"),
                Map.of("NATS_CREDS_FILE", "/c", "NATS_TOKEN", "t"),
                Map.of("NATS_USER", "u", "NATS_PASSWORD", "p", "NATS_TOKEN", "t")}) {
            var e = assertThrows(IllegalArgumentException.class, () -> of(env).validate(), env.toString());
            assertTrue(e.getMessage().contains("NATS_"), e.getMessage());
        }
    }

    @Test
    void userAndPasswordAndTokenReachTheOptions() {
        Options up = of(Map.of("NATS_USER", "alice", "NATS_PASSWORD", "s3cret")).configure(builder()).build();
        assertEquals("alice", up.getUsername());
        assertEquals("s3cret", new String(up.getPasswordChars()));
        Options tok = of(Map.of("NATS_TOKEN", "tok")).configure(builder()).build();
        assertEquals("tok", new String(tok.getAuthHandler() == null ? tok.getTokenChars() : new char[0]));
    }

    @Test
    void inboxPrefixReachesTheOptionsAndBlankIsAbsent() {
        var s = of(Map.of("NATS_INBOX_PREFIX", " _INBOX.alpha.scout.agent "));
        assertEquals("_INBOX.alpha.scout.agent", s.inboxPrefix());
        assertEquals("_INBOX.alpha.scout.agent.", s.configure(builder()).build().getInboxPrefix());
        assertTrue(s.describe().contains("_INBOX.alpha.scout.agent"));
        assertEquals("", of(Map.of("NATS_INBOX_PREFIX", "  ")).inboxPrefix());
        assertEquals("_INBOX.", of(Map.of()).configure(builder()).build().getInboxPrefix());
    }

    @Test
    void theControlLineHoldsAJwtThatCarriesAWholePermissionProfile() {
        Options options = of(Map.of()).configure(builder()).build();
        assertEquals(NatsConnectionSettings.MAX_CONTROL_LINE, options.getMaxControlLine());
        assertTrue(options.getMaxControlLine() >= 8 * 1024, "a crew agent's CONNECT line is over 5 KiB");
    }

    @Test
    void withUrlKeepsTheInboxPrefix() {
        var s = of(Map.of("NATS_INBOX_PREFIX", "_INBOX.a.b.agent"));
        assertEquals("_INBOX.a.b.agent", s.withUrl("nats://x:4222").inboxPrefix());
    }

    @Test
    void describeNeverShowsASecret() {
        String d = of(Map.of("NATS_USER", "alice", "NATS_PASSWORD", "hunter2")).describe();
        assertFalse(d.contains("alice") || d.contains("hunter2"), d);
    }

    @Test
    void aMissingOrWrongFileFailsNamingItsVariable(@TempDir Path dir) throws Exception {
        var missing = of(Map.of("NATS_CA_FILE", dir.resolve("absent").toString()));
        assertTrue(assertThrows(IllegalArgumentException.class, () -> missing.configure(builder()))
                .getMessage().contains("NATS_CA_FILE"));

        Path notPem = Files.writeString(dir.resolve("ca.crt"), "not a certificate");
        var wrongCa = of(Map.of("NATS_CA_FILE", notPem.toString()));
        assertThrows(IllegalArgumentException.class, () -> wrongCa.configure(builder()));

        Path empty = Files.writeString(dir.resolve("empty.creds"), "");
        var emptyCreds = of(Map.of("NATS_CREDS_FILE", empty.toString()));
        assertTrue(assertThrows(IllegalArgumentException.class, () -> emptyCreds.configure(builder()))
                .getMessage().contains("empty"));
    }

    @Test
    void aKeyThatIsNotPkcs8IsRefusedWithTheConversionToDo(@TempDir Path dir) throws Exception {
        Path key = Files.writeString(dir.resolve("k.pem"), "-----BEGIN RSA PRIVATE KEY-----\nAAAA\n-----END RSA PRIVATE KEY-----\n");
        Path cert = Files.writeString(dir.resolve("c.pem"), "x");
        var s = of(Map.of("NATS_CLIENT_CERT_FILE", cert.toString(), "NATS_CLIENT_KEY_FILE", key.toString()));
        var e = assertThrows(IllegalArgumentException.class, () -> s.configure(builder()));
        assertTrue(e.getMessage().contains("PKCS#8") || e.getMessage().contains("PEM"), e.getMessage());
    }

    @Test
    void aPkcs8KeyNoAlgorithmAcceptsIsRefusedWithAnExplainedFailureNotANullPointer(@TempDir Path dir) throws Exception {
        Path key = Files.writeString(dir.resolve("k.pem"), "-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----\n");
        Path cert = Files.writeString(dir.resolve("c.pem"), "x");
        var s = of(Map.of("NATS_CLIENT_CERT_FILE", cert.toString(), "NATS_CLIENT_KEY_FILE", key.toString()));
        var e = assertThrows(IllegalArgumentException.class, () -> s.configure(builder()));
        assertTrue(e.getMessage().contains("unusable"), e.getMessage());
    }

    @Test
    void theClientReconnectsForever() {
        Options options = of(Map.of()).configure(builder()).build();
        assertEquals(-1, options.getMaxReconnect());
        assertEquals(NatsConnectionSettings.RECONNECT_WAIT, options.getReconnectWait());
    }

    private static String creds(String jwt, NKey key) {
        return "-----BEGIN NATS USER JWT-----\n" + jwt + "\n------END NATS USER JWT------\n\n"
                + "-----BEGIN USER NKEY SEED-----\n" + new String(key.getSeed())
                + "\n------END USER NKEY SEED------\n";
    }

    @Test
    void theCredsFileIsReadAgainOnEveryConnect(@TempDir Path dir) throws Exception {
        NKey first = NKey.createUser(new SecureRandom());
        NKey second = NKey.createUser(new SecureRandom());
        Path file = Files.writeString(dir.resolve("door.creds"), creds("jwt-one", first));
        Options options = of(Map.of("NATS_CREDS_FILE", file.toString())).configure(builder()).build();
        var handler = options.getAuthHandler();
        assertEquals("jwt-one", new String(handler.getJWT()));
        assertEquals(new String(first.getPublicKey()), new String(handler.getID()));

        // The operator re-mints a revoked credential into the same file.
        Files.writeString(file, creds("jwt-two", second));
        assertEquals("jwt-two", new String(handler.getJWT()), "the next attempt must read the new credential");
        assertEquals(new String(second.getPublicKey()), new String(handler.getID()));
    }
}
