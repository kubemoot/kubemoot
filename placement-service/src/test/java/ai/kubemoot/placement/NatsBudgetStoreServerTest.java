package ai.kubemoot.placement;

import io.nats.client.Connection;
import io.nats.client.KeyValue;
import io.nats.client.Nats;
import io.nats.client.api.KeyValueConfiguration;
import io.nats.client.api.StorageType;
import org.junit.jupiter.api.AfterAll;
import org.junit.jupiter.api.BeforeAll;
import org.junit.jupiter.api.Tag;
import org.junit.jupiter.api.Test;

import java.io.File;
import java.net.ServerSocket;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.concurrent.TimeUnit;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.junit.jupiter.api.Assertions.fail;
import static org.junit.jupiter.api.Assumptions.assumeTrue;

/**
 * The budget store against a real nats-server (runs when NATS_SERVER_BIN or a nats-server on the PATH
 * is there): the compare-and-set outcomes the ledger relies on.
 */
@Tag("medium")
class NatsBudgetStoreServerTest {

    private static Process server;
    private static Path storeDir;
    private static Connection connection;
    private static NatsBudgetStore store;
    private static KeyValue kv;

    private static File binary() {
        String named = System.getenv("NATS_SERVER_BIN");
        if (named != null && new File(named).canExecute()) {
            return new File(named);
        }
        String path = System.getenv("PATH");
        for (String dir : path == null ? new String[0] : path.split(File.pathSeparator)) {
            File candidate = new File(dir, "nats-server");
            if (candidate.canExecute()) {
                return candidate;
            }
        }
        return null;
    }

    @BeforeAll
    static void start() throws Exception {
        File bin = binary();
        assumeTrue(bin != null, "no nats-server binary");
        int port;
        try (ServerSocket s = new ServerSocket(0)) {
            port = s.getLocalPort();
        }
        storeDir = Files.createTempDirectory("nats-budget");
        server = new ProcessBuilder(bin.getPath(), "-js", "-p", String.valueOf(port), "-sd", storeDir.toString())
                .redirectErrorStream(true).redirectOutput(storeDir.resolve("server.log").toFile()).start();
        String url = "nats://127.0.0.1:" + port;
        for (int i = 0; i < 50 && connection == null; i++) {
            try {
                connection = Nats.connect(url);
            } catch (Exception e) {
                if (server.waitFor(100, TimeUnit.MILLISECONDS)) {
                    fail("nats-server exited with " + server.exitValue());
                }
            }
        }
        if (connection == null) {
            fail("nats-server did not start");
        }
        connection.keyValueManagement().create(KeyValueConfiguration.builder()
                .name("kubemoot_moot_budget").storageType(StorageType.Memory).build());
        store = new NatsBudgetStore(connection);
        kv = connection.keyValue("kubemoot_moot_budget");
    }

    @AfterAll
    static void stop() throws Exception {
        if (connection != null) {
            connection.close();
        }
        if (server != null) {
            server.destroy();
            server.waitFor(5, TimeUnit.SECONDS);
        }
    }

    private static byte[] bytes(String s) {
        return s.getBytes(StandardCharsets.UTF_8);
    }

    @Test
    void createWritesOnceAndTheSecondCreateLosesWithoutAnError() throws Exception {
        assertTrue(store.create("a.used", bytes("1")));
        assertFalse(store.create("a.used", bytes("2")), "another writer created it first");
        assertEquals("1", new String(store.get("a.used").orElseThrow().value(), StandardCharsets.UTF_8));
    }

    @Test
    void updateNeedsTheRevisionItNames() throws Exception {
        store.create("b.used", bytes("1"));
        long revision = store.get("b.used").orElseThrow().revision();

        assertTrue(store.update("b.used", bytes("2"), revision));
        assertFalse(store.update("b.used", bytes("3"), revision), "the key moved on, so a stale revision loses");
        assertEquals("2", new String(store.get("b.used").orElseThrow().value(), StandardCharsets.UTF_8));
    }

    @Test
    void aKeyThatWasNeverWrittenReadsAsEmpty() throws Exception {
        assertTrue(store.get("never.used").isEmpty());
    }

    @Test
    void aDeletedKeyReadsAsEmptyAndCanBeCreatedAgain() throws Exception {
        store.create("c.used", bytes("1"));
        kv.delete("c.used");

        assertTrue(store.get("c.used").isEmpty());
        assertTrue(store.create("c.used", bytes("fresh")), "a Moot recreated in the namespace starts a new record");
        assertEquals("fresh", new String(store.get("c.used").orElseThrow().value(), StandardCharsets.UTF_8));
    }
}
