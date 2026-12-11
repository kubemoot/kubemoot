package ai.kubemoot.agent.nats;

import io.nats.client.AuthHandler;
import io.nats.client.Connection;
import io.nats.client.ConnectionListener;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;

import java.io.IOException;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.List;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicInteger;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.timeout;
import static org.mockito.Mockito.times;
import static org.mockito.Mockito.verify;
import static org.mockito.Mockito.verifyNoMoreInteractions;

/** A credential the operator reissues reaches a connection that is already open: it is made again. */
class CredsReloadTest {

    @TempDir
    Path dir;

    /** Stands for the handler that reads the creds file: it only counts the reads. */
    private static AuthHandler reader(AtomicInteger reads) {
        return new AuthHandler() {
            @Override
            public char[] getID() {
                return "id".toCharArray();
            }

            @Override
            public byte[] sign(byte[] nonce) {
                return nonce;
            }

            @Override
            public char[] getJWT() {
                reads.incrementAndGet();
                return "jwt".toCharArray();
            }
        };
    }

    private Path creds(String content) throws IOException {
        Path f = dir.resolve("nats.creds");
        Files.writeString(f, content);
        return f;
    }

    @Test
    void aChangedFileAfterTheConnectionWasMadeForcesAReconnect() throws IOException {
        Path f = creds("v1");
        var reload = new CredsReload(f);
        var reads = new AtomicInteger();
        reload.wrap(reader(reads)).getJWT();
        assertEquals(1, reads.get(), "the wrapper still reads through the real handler");

        Files.writeString(f, "v2 with new grants");
        var calls = new AtomicInteger();
        assertTrue(reload.reloadIfChanged(calls::incrementAndGet));
        assertEquals(1, calls.get());
    }

    @Test
    void theSameContentNeverReconnects() throws IOException {
        Path f = creds("v1");
        var reload = new CredsReload(f);
        reload.wrap(reader(new AtomicInteger())).getJWT();
        Files.writeString(f, "v1");
        assertFalse(reload.reloadIfChanged(() -> {
            throw new AssertionError("reconnected for an unchanged credential");
        }));
    }

    @Test
    void aReconnectThatReadsTheNewFileSettlesAndDoesNotLoop() throws IOException {
        Path f = creds("v1");
        var reload = new CredsReload(f);
        var handler = reload.wrap(reader(new AtomicInteger()));
        handler.getJWT();
        Files.writeString(f, "v2");
        var calls = new AtomicInteger();
        assertTrue(reload.reloadIfChanged(() -> {
            calls.incrementAndGet();
            handler.getJWT();
        }));
        assertFalse(reload.reloadIfChanged(calls::incrementAndGet));
        assertEquals(1, calls.get());
    }

    @Test
    void nothingHappensBeforeTheFirstReadOrWhenTheFileIsGone() throws IOException {
        Path f = creds("v1");
        var reload = new CredsReload(f);
        assertFalse(reload.reloadIfChanged(() -> {
            throw new AssertionError("no connection was made yet");
        }));
        reload.wrap(reader(new AtomicInteger())).getJWT();
        Files.delete(f);
        assertFalse(reload.reloadIfChanged(() -> {
            throw new AssertionError("an unreadable file is not a new credential");
        }));
    }

    /** The whole path: a connection event starts the watch, a rewrite of the mounted file reconnects once. */
    @Test
    void rewritingTheFileUnderTheWatchReconnectsTheOpenConnection() throws Exception {
        Path f = creds("v1");
        var reload = new CredsReload(f);
        try {
            reload.wrap(reader(new AtomicInteger())).getJWT();
            Connection conn = mock(Connection.class);
            reload.connectionEvent(conn, ConnectionListener.Events.CONNECTED);

            Path next = dir.resolve("nats.creds.next");
            Files.writeString(next, "v2 with new grants");
            Files.move(next, f, java.nio.file.StandardCopyOption.REPLACE_EXISTING, java.nio.file.StandardCopyOption.ATOMIC_MOVE);

            verify(conn, timeout(TimeUnit.SECONDS.toMillis(10)).atLeastOnce()).forceReconnect();
        } finally {
            reload.close();
        }
    }

    @Test
    void aConnectionThatIsNotUpYetOrADisconnectEventStartsNothing() throws Exception {
        Path f = creds("v1");
        var reload = new CredsReload(f);
        Connection conn = mock(Connection.class);
        reload.connectionEvent(conn, ConnectionListener.Events.DISCONNECTED);
        verifyNoMoreInteractions(conn);
        reload.close();
        verify(conn, times(0)).forceReconnect();
    }

    /** A credential reissued after the connection read the file and before the watch was registered raises no event. */
    @Test
    void aChangeBetweenTheReadAndTheWatchIsCaughtAtRegistration() throws Exception {
        Path f = creds("v1");
        var reload = new CredsReload(f);
        try {
            reload.wrap(reader(new AtomicInteger())).getJWT();
            Files.writeString(f, "v2 reissued before the watch");
            Connection conn = mock(Connection.class);
            reload.connectionEvent(conn, ConnectionListener.Events.CONNECTED);
            verify(conn, timeout(TimeUnit.SECONDS.toMillis(5)).atLeastOnce()).forceReconnect();
        } finally {
            reload.close();
        }
    }

    /** The watch, its WatchService and its thread end with the connection, and a later connection starts them again. */
    @Test
    void theWatchEndsWhenTheConnectionClosesAndStartsAgainWithTheNextConnection() throws Exception {
        Path f = creds("v1");
        var reload = new CredsReload(f);
        try {
            reload.wrap(reader(new AtomicInteger())).getJWT();
            Connection first = mock(Connection.class);
            reload.connectionEvent(first, ConnectionListener.Events.CONNECTED);
            assertTrue(reload.watching());
            assertTrue(watchThreads() >= 1);

            reload.connectionEvent(first, ConnectionListener.Events.CLOSED);
            assertFalse(reload.watching());
            for (Thread watcher : watchers()) {
                watcher.join(TimeUnit.SECONDS.toMillis(5));
            }
            assertEquals(0, watchThreads(), "the watch thread ended");

            Connection second = mock(Connection.class);
            reload.connectionEvent(second, ConnectionListener.Events.CONNECTED);
            assertTrue(reload.watching());
        } finally {
            reload.close();
        }
    }

    private static List<Thread> watchers() {
        return Thread.getAllStackTraces().keySet().stream()
                .filter(t -> t.getName().equals("nats-creds-watch") && t.isAlive()).toList();
    }

    private static long watchThreads() {
        return watchers().size();
    }
}
