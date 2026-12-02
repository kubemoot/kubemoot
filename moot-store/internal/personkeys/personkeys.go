// Package personkeys keeps the verifier of the Moot door's person assertions current with the key
// file the operator publishes. The operator may make or repair the key after the store started, and
// a store that read the file once would refuse every assertion until it was restarted.
package personkeys

import (
	"errors"
	"os"
	"sync"
	"time"

	"github.com/kubemoot/kubemoot/operator/pkg/identity"
)

// Source answers with the verifier for the key file as it is now.
type Source struct {
	path      string
	namespace string
	now       func() time.Time

	mu       sync.Mutex
	modTime  time.Time
	size     int64
	loaded   bool
	verifier *identity.PersonVerifier
}

// New builds a source over the key file at path for the Moot in namespace; now is the clock, nil
// for the system's.
func New(path, namespace string, now func() time.Time) *Source {
	return &Source{path: path, namespace: namespace, now: now}
}

// Current is the verifier for the file's present content: nil when the file is missing or holds no
// usable key, which gives no runtime a person scope. It re-reads the file only when its size or
// modification time changed, and a file that stops being usable keeps no stale key.
func (s *Source) Current() *identity.PersonVerifier {
	s.mu.Lock()
	defer s.mu.Unlock()
	info, err := os.Stat(s.path)
	if err != nil {
		s.loaded, s.verifier = false, nil
		return nil
	}
	if s.loaded && info.ModTime().Equal(s.modTime) && info.Size() == s.size {
		return s.verifier
	}
	s.modTime, s.size, s.loaded = info.ModTime(), info.Size(), true
	s.verifier = s.read()
	return s.verifier
}

func (s *Source) read() *identity.PersonVerifier {
	data, err := os.ReadFile(s.path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil
	}
	keys := identity.SplitPEMs(string(data))
	if len(keys) == 0 {
		return nil
	}
	v, err := identity.NewPersonVerifier(keys, s.namespace, s.now)
	if err != nil {
		return nil
	}
	return v
}
