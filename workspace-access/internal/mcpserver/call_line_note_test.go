package mcpserver

import (
	"strings"
	"testing"
)

// What a call line in a finding is, is said once, in the descriptions of the tools that read a
// key, so no crew's prompt or tool override has to say it.
func TestKeyReadingToolsDescribeTheCallLine(t *testing.T) {
	for name, d := range map[string]string{"head": headDescription, "tail": tailDescription, "grep": grepDescription, "list": listDescription} {
		for _, want := range []string{"[CALL ...]", "[RESULT]", "[EMPTY RESULT]", "[FAILED RESULT]", "args cut at", "stored=no", "[NOT STORED"} {
			if !strings.Contains(d, want) {
				t.Errorf("workspace_%s description lacks %q", name, want)
			}
		}
	}
}
