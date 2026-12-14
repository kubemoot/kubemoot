/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package enginetest

import (
	"fmt"
	"runtime"
	"strings"
	"sync"
	"testing"
)

// recorder is a testing.TB that records failures instead of failing the test,
// so a check can be run against an adapter that is meant to fail it.
type recorder struct {
	testing.TB
	mu       sync.Mutex
	failures []string
}

func (r *recorder) fail(msg string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.failures = append(r.failures, msg)
}

func (r *recorder) Error(args ...any)                 { r.fail(fmt.Sprint(args...)) }
func (r *recorder) Errorf(format string, args ...any) { r.fail(fmt.Sprintf(format, args...)) }
func (r *recorder) Fatal(args ...any)                 { r.fail(fmt.Sprint(args...)); runtime.Goexit() }
func (r *recorder) Fatalf(format string, args ...any) {
	r.fail(fmt.Sprintf(format, args...))
	runtime.Goexit()
}
func (r *recorder) FailNow() { runtime.Goexit() }

// Failures runs the named conformance check against c and returns what it
// reported as failures, joined by newlines; empty means the adapter passed. It
// is how a test proves the suite rejects an adapter that is wrong.
func Failures(t *testing.T, c Case, checkName string) string {
	t.Helper()
	for _, ch := range checks {
		if ch.name == checkName {
			rec := &recorder{TB: t}
			done := make(chan struct{})
			go func() {
				defer close(done)
				ch.run(rec, c)
			}()
			<-done
			rec.mu.Lock()
			defer rec.mu.Unlock()
			return strings.Join(rec.failures, "\n")
		}
	}
	t.Fatalf("no conformance check named %q", checkName)
	return ""
}
