package natsconn

import (
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"os"
	"path/filepath"
	"sync"

	"github.com/fsnotify/fsnotify"
	"github.com/nats-io/nats.go"
)

// A NATS connection keeps the permissions it was admitted with, so a credential the operator reissues
// with new grants reaches nothing until the connection is made again. credsReload makes it be made
// again, with the same semantics as the Java components' CredsReload (NatsConnectionSettings): the file
// is hashed just before each read by the auth callback, and when the directory it lives in changes (the
// kubelet swaps a mounted Secret's contents with a symlink rename, which is a directory event) the file
// is hashed again; a different hash means the connection was made with an older credential, so it is
// forced to reconnect, which reads the new file. A rewrite with the same content does nothing. The hash
// is taken before the read, so a change between the two ends in one extra reconnect, never a missed one.
type credsReload struct {
	path string
	mu   sync.Mutex
	used string // the hash taken before the last read; empty until the first read
}

// One credsReload belongs to one connection: Connect makes a new one with the options of each dial, so
// two connections that read the same file each follow, and are reconnected on, their own content.

// option wraps inner (nats.UserCredentials of the file) so each read of the file is preceded by
// recording its hash.
func (r *credsReload) option(inner nats.Option) nats.Option {
	return func(o *nats.Options) error {
		if err := inner(o); err != nil {
			return err
		}
		read := o.UserJWT
		o.UserJWT = func() (string, error) {
			r.record()
			return read()
		}
		return nil
	}
}

func (r *credsReload) record() {
	if h := hashFile(r.path); h != "" {
		r.mu.Lock()
		r.used = h
		r.mu.Unlock()
	}
}

// changed reports whether the file no longer holds what the connection was made with. An unread or
// unreadable file is not a change.
func (r *credsReload) changed() bool {
	now := hashFile(r.path)
	r.mu.Lock()
	defer r.mu.Unlock()
	return now != "" && r.used != "" && now != r.used
}

// reloadIfChanged calls reconnect when the file changed, and says whether it did.
func (r *credsReload) reloadIfChanged(reconnect func()) bool {
	if !r.changed() {
		return false
	}
	slog.Info("The NATS credential file changed; reconnecting to use it")
	reconnect()
	return true
}

// watch watches the file's directory for conn and reconnects it when the file changed. The watch ends
// when the connection closes: the component's own closed handler is kept and called after. The returned
// channel closes when the watch has ended.
func (r *credsReload) watch(conn *nats.Conn) <-chan struct{} {
	stop := make(chan struct{})
	var once sync.Once
	end := func() { once.Do(func() { close(stop) }) }
	prev := conn.Opts.ClosedCB
	conn.SetClosedHandler(func(c *nats.Conn) {
		end()
		if prev != nil {
			prev(c)
		}
	})
	if conn.IsClosed() { // closed before the handler was set
		end()
	}
	reconnect := func() {
		if err := conn.ForceReconnect(); err != nil {
			slog.Warn("Reconnecting with the new NATS credential failed", "error", err)
		}
	}
	done, err := watchDir(r, reconnect, stop)
	if err != nil {
		slog.Warn("Not watching the NATS credential file for a new credential", "error", err)
		closed := make(chan struct{})
		close(closed)
		return closed
	}
	return done
}

// watchDir watches the directory of r's file and calls reconnect on each directory event that finds the
// file changed, until stop closes; the returned channel closes when the watch has ended. Once the watch
// is registered it checks the file once more, so a credential reissued between the read and the
// registration is not missed.
func watchDir(r *credsReload, reconnect func(), stop <-chan struct{}) (<-chan struct{}, error) {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}
	if err := w.Add(filepath.Dir(r.path)); err != nil {
		_ = w.Close()
		return nil, err
	}
	r.reloadIfChanged(reconnect)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() { _ = w.Close() }()
		for {
			select {
			case <-stop:
				return
			case _, ok := <-w.Events:
				if !ok {
					return
				}
				r.reloadIfChanged(reconnect)
			case err, ok := <-w.Errors:
				if !ok {
					return
				}
				slog.Warn("The NATS credential watch failed", "error", err)
			}
		}
	}()
	return done, nil
}

// hashFile is a hash of the file's content, or empty when it cannot be read (a swap in progress; the
// next event asks again).
func hashFile(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
