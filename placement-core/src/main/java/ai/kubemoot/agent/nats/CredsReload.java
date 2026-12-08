package ai.kubemoot.agent.nats;

import io.nats.client.AuthHandler;
import io.nats.client.Connection;
import io.nats.client.ConnectionListener;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

import java.io.IOException;
import java.nio.file.ClosedWatchServiceException;
import java.nio.file.FileSystems;
import java.nio.file.Files;
import java.nio.file.Path;
import java.nio.file.StandardWatchEventKinds;
import java.nio.file.WatchService;
import java.security.MessageDigest;
import java.security.NoSuchAlgorithmException;
import java.util.HexFormat;
import java.util.concurrent.atomic.AtomicReference;

/**
 * Makes a client pick up a credential the operator reissues. The auth handler already reads the creds
 * file on every connect, but an open connection keeps the permissions it was admitted with, so a new
 * credential with new grants reaches nothing until the connection is made again.
 *
 * <p>The state that decides is the file: the handler records a hash of the file just before each read,
 * and when the directory the file lives in changes (the kubelet swaps a mounted Secret's contents with
 * a symlink rename, which is a directory event), the file is hashed again; a different hash means the
 * connection was made with an older credential, so it is made again with {@code forceReconnect}. A
 * rewrite with the same content does nothing. The hash is taken before the handler reads, so a change
 * between the two ends in one extra reconnect, never in a missed one.</p>
 *
 * <p>Used as the connection's auth wrapper and listener; the watcher starts with the first connection.</p>
 */
public final class CredsReload implements ConnectionListener {

    private static final Logger log = LoggerFactory.getLogger(CredsReload.class);

    private final Path file;
    private final AtomicReference<String> used = new AtomicReference<>();
    private final AtomicReference<Connection> connection = new AtomicReference<>();
    private volatile boolean watching;
    private WatchService watcher;

    public CredsReload(Path file) {
        this.file = file.toAbsolutePath();
    }

    /** Wraps the handler that reads the creds file so each read records which content it follows. */
    public AuthHandler wrap(AuthHandler delegate) {
        return new AuthHandler() {
            @Override
            public char[] getID() {
                return delegate.getID();
            }

            @Override
            public byte[] sign(byte[] nonce) {
                return delegate.sign(nonce);
            }

            @Override
            public char[] getJWT() {
                used.set(hash());
                return delegate.getJWT();
            }
        };
    }

    @Override
    public void connectionEvent(Connection conn, Events type) {
        if (type == Events.CONNECTED || type == Events.RECONNECTED) {
            connection.set(conn);
            startWatching();
        }
    }

    /** Reconnects when the file no longer holds what the connection was made with; false when it does. */
    boolean reloadIfChanged(Runnable reconnect) {
        String now = hash();
        String before = used.get();
        if (now == null || before == null || now.equals(before)) {
            return false;
        }
        log.info("The NATS credential file changed; reconnecting to use it");
        reconnect.run();
        return true;
    }

    private void onChange() {
        Connection conn = connection.get();
        if (conn == null) {
            return;
        }
        reloadIfChanged(() -> {
            try {
                conn.forceReconnect();
            } catch (IOException e) {
                log.warn("Reconnecting with the new NATS credential failed: {}", e.getMessage());
            } catch (InterruptedException e) {
                Thread.currentThread().interrupt();
            }
        });
    }

    private synchronized void startWatching() {
        if (watching) {
            return;
        }
        try {
            watcher = FileSystems.getDefault().newWatchService();
            file.getParent().register(watcher, StandardWatchEventKinds.ENTRY_CREATE,
                    StandardWatchEventKinds.ENTRY_MODIFY, StandardWatchEventKinds.ENTRY_DELETE);
        } catch (IOException | RuntimeException e) {
            log.warn("Not watching the NATS credential file for a new credential: {}", e.getMessage());
            return;
        }
        watching = true;
        Thread t = new Thread(this::watch, "nats-creds-watch");
        t.setDaemon(true);
        t.start();
    }

    private void watch() {
        try {
            while (true) {
                var key = watcher.take();
                key.pollEvents();
                if (!key.reset()) {
                    return;
                }
                onChange();
            }
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
        } catch (ClosedWatchServiceException e) {
            log.debug("The NATS credential watch was closed");
        }
    }

    /** Stops watching. */
    public synchronized void close() {
        if (watcher != null) {
            try {
                watcher.close();
            } catch (IOException e) {
                log.debug("Closing the credential watch failed: {}", e.getMessage());
            }
        }
    }

    /** A hash of the file's content, or null when it cannot be read (a swap in progress; the next event asks again). */
    private String hash() {
        try {
            byte[] digest = MessageDigest.getInstance("SHA-256").digest(Files.readAllBytes(file));
            return HexFormat.of().formatHex(digest);
        } catch (IOException | NoSuchAlgorithmException e) {
            return null;
        }
    }
}
