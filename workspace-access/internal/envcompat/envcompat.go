// Package envcompat reads the component's WORKSPACE_* environment variables and falls back to
// the ARTIFACT_* name each one had before the discussion's artifacts became its workspace. The
// old names keep working for one release; using one logs a warning, once per variable.
package envcompat

import (
	"strings"
	"sync"

	"github.com/kubemoot/kubemoot/operator/pkg/bus"
)

const (
	currentPrefix = "WORKSPACE_"
	legacyPrefix  = "ARTIFACT_"
)

// Wrap returns a lookup that answers a WORKSPACE_X name from that variable, or, when it is
// empty, from ARTIFACT_X. warn is called once per legacy variable that supplied a value. A name
// that does not start with WORKSPACE_ is passed through.
func Wrap(getenv func(string) string, warn func(format string, args ...any)) func(string) string {
	var warned sync.Map
	return func(name string) string {
		v := getenv(name)
		rest, isCurrent := strings.CutPrefix(name, currentPrefix)
		if v != "" || !isCurrent {
			return v
		}
		legacy := legacyPrefix + rest
		v = getenv(legacy)
		if v != "" {
			if _, seen := warned.LoadOrStore(legacy, true); !seen {
				warn("%s is deprecated and is removed in the next release; set %s instead", legacy, name)
			}
		}
		return v
	}
}

// Buckets are the buckets a reader tries: WORKSPACE_BUCKET, else the legacy ARTIFACT_BUCKET (with
// its warning), else the crew's own workspace bucket. A crew's user holds a grant on its own bucket
// only, so there is no second bucket to fall back to. raw reads the environment without the
// ARTIFACT_ fallback, so the two variables stay separate.
func Buckets(raw func(string) string, warn func(format string, args ...any), crew string) []string {
	if v := raw(currentPrefix + "BUCKET"); v != "" {
		return []string{v}
	}
	if v := raw(legacyPrefix + "BUCKET"); v != "" {
		warn("%sBUCKET is deprecated and is removed in the next release; set %sBUCKET instead", legacyPrefix, currentPrefix)
		return []string{v}
	}
	return []string{bus.CrewAsset(bus.WorkspaceBase, crew)}
}
