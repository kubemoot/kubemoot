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
	once sync.Once
}

// reloads holds one credsReload per creds file, so Options (which records) and Watch (which reacts)
// share the state however a component dials.
var reloads sync.Map

func reloadFor(path string) *credsReload {
	r, _ := reloads.LoadOrStore(path, &credsReload{path: path})
	return r.(*credsReload)
}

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

// watch starts, once per file, a watch on the file's directory that reconnects conn on a changed file.
// It stops at the first directory event after the connection is closed.
func (r *credsReload) watch(conn *nats.Conn) {
	r.once.Do(func() {
		reconnect := func() {
			if err := conn.ForceReconnect(); err != nil {
				slog.Warn("Reconnecting with the new NATS credential failed", "error", err)
			}
		}
		if err := watchDir(r, reconnect, conn.IsClosed); err != nil {
			slog.Warn("Not watching the NATS credential file for a new credential", "error", err)
		}
	})
}

// watchDir watches the directory of r's file and calls reconnect on each directory event that finds the
// file changed. stopped, when given, ends the watch at the first event after it reports true.
func watchDir(r *credsReload, reconnect func(), stopped ...func() bool) error {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}
	if err := w.Add(filepath.Dir(r.path)); err != nil {
		_ = w.Close()
		return err
	}
	go func() {
		defer func() { _ = w.Close() }()
		for {
			select {
			case _, ok := <-w.Events:
				if !ok || (len(stopped) > 0 && stopped[0]()) {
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
	return nil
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

// WatchCreds makes conn reconnect when the credential file of c changes content, for a component that
// dials with Options and RecoveryOptions itself; Connect does it already. A Config with no creds file
// does nothing.
func (c Config) WatchCreds(conn *nats.Conn) {
	if c.CredsFile != "" && conn != nil {
		reloadFor(c.CredsFile).watch(conn)
	}
}
