package bus

import (
	"encoding/json"
	"testing"

	"github.com/kubemoot/kubemoot/agent-sidecar/internal/a2a"
)

// evidenceOf is what a terminal signal would carry under the metadata's evidence key.
func evidenceOf(t *testing.T, out a2a.Outcome, claimsSourced bool) string {
	t.Helper()
	md := map[string]any{}
	annotate(md, out, claimsSourced)
	b, err := json.Marshal(md["evidence"])
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestClaimsOffPublishesTheEvidenceByteForByteAsBeforeClaimsExisted(t *testing.T) {
	old := a2a.Outcome{Signal: a2a.SignalAgree, Evidence: []a2a.Evidence{{Tool: "nodes_list", Note: "labels"}}}
	if got, want := evidenceOf(t, old, false), `[{"tool":"nodes_list","note":"labels"}]`; got != want {
		t.Errorf("old shape, off: %s, want %s", got, want)
	}
	// A harness that sends claims to a crew that did not turn them on: nothing of them is published.
	sent := a2a.Outcome{Signal: a2a.SignalAgree, Evidence: []a2a.Evidence{
		{Tool: "nodes_list", Note: "labels", Claim: "c", Refs: []string{"a/001-nodes_list"}},
		{Claim: "only a claim", Refs: []string{"a/001-nodes_list"}},
	}}
	if got, want := evidenceOf(t, sent, false), `[{"tool":"nodes_list","note":"labels"}]`; got != want {
		t.Errorf("claims sent, off: %s, want %s", got, want)
	}
	onlyClaims := a2a.Outcome{Signal: a2a.SignalAgree, Evidence: []a2a.Evidence{{Claim: "c"}}}
	md := map[string]any{}
	annotate(md, onlyClaims, false)
	if _, ok := md["evidence"]; ok {
		t.Errorf("claims alone, off: the evidence key must be absent: %v", md)
	}
}

func TestClaimsOnPublishesTheClaimsAndTheirRefsAndOldEntriesUnchanged(t *testing.T) {
	out := a2a.Outcome{Signal: a2a.SignalAgree, Evidence: []a2a.Evidence{
		{Tool: "t", Note: "n"},
		{Claim: "gpu-1 has 24GB", Refs: []string{"gpu/001-nodes_list"}},
		{Claim: "no refs"},
	}}
	want := `[{"tool":"t","note":"n"},{"claim":"gpu-1 has 24GB","refs":["gpu/001-nodes_list"]},{"claim":"no refs"}]`
	if got := evidenceOf(t, out, true); got != want {
		t.Errorf("on: %s, want %s", got, want)
	}
}
