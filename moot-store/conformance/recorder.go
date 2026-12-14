package conformance

import (
	"fmt"
	"runtime"
	"testing"
)

func (r *recorder) Error(args ...any) { r.failures = append(r.failures, fmt.Sprint(args...)) }
func (r *recorder) Errorf(format string, args ...any) {
	r.failures = append(r.failures, fmt.Sprintf(format, args...))
}
func (r *recorder) Fatal(args ...any)                 { r.Error(args...); runtime.Goexit() }
func (r *recorder) Fatalf(format string, args ...any) { r.Errorf(format, args...); runtime.Goexit() }
func (r *recorder) FailNow()                          { runtime.Goexit() }
func (r *recorder) Skip(args ...any)                  { runtime.Goexit() }
func (r *recorder) Skipf(string, ...any)              { runtime.Goexit() }

// recorder is a testing.TB that records failures instead of failing the test.
type recorder struct {
	testing.TB
	failures []string
}

// Failures runs the named check against the store and returns what it reported as failures, joined by
// newlines; empty means the store passed. It is how a test proves the suite rejects a store that is wrong.
func Failures(t *testing.T, cfg Config, checkName string) string {
	t.Helper()
	for _, c := range checks {
		if c.name != checkName {
			continue
		}
		rec := &recorder{TB: t}
		done := make(chan struct{})
		go func() {
			defer close(done)
			c.run(rec, newRig(rec, cfg))
		}()
		<-done
		return failureText(rec.failures)
	}
	t.Fatalf("no conformance check named %q", checkName)
	return ""
}
