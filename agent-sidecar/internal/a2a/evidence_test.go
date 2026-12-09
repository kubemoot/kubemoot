package a2a

import (
	"encoding/json"
	"reflect"
	"testing"
)

const refKey = "a/001-t"

func readEvidence(t *testing.T, raw string) []Evidence {
	t.Helper()
	var d struct {
		Evidence []Evidence `json:"evidence"`
	}
	if err := json.Unmarshal([]byte(raw), &d); err != nil {
		t.Fatalf("a harness's evidence must never fail the result: %v", err)
	}
	return d.Evidence
}

func TestEvidenceOldAndNewShapesRead(t *testing.T) {
	cases := map[string]struct {
		raw  string
		want []Evidence
	}{
		"the old shape, a tool and a note": {
			`{"evidence":[{"tool":"nodes_list","note":"labels"}]}`,
			[]Evidence{{Tool: "nodes_list", Note: "labels"}}},
		"a claim with refs": {
			`{"evidence":[{"claim":"gpu-1 has 24GB","refs":["gpu/001-nodes_list","Document: docs/a.md"]}]}`,
			[]Evidence{{Claim: "gpu-1 has 24GB", Refs: []string{"gpu/001-nodes_list", "Document: docs/a.md"}}}},
		"a tool, a note and a claim together": {
			`{"evidence":[{"tool":"t","note":"n","claim":"c","refs":["a/001-t"]}]}`,
			[]Evidence{{Tool: "t", Note: "n", Claim: "c", Refs: []string{refKey}}}},
		"a claim with no refs": {
			`{"evidence":[{"claim":"c"}]}`, []Evidence{{Claim: "c"}}},
		"refs as one string": {
			`{"evidence":[{"claim":"c","refs":"a/001-t"}]}`, []Evidence{{Claim: "c", Refs: []string{refKey}}}},
		"refs that are not text stay as blank ones, never repaired": {
			`{"evidence":[{"claim":"c","refs":["a/001-t",7,null,{"k":1}]}]}`,
			[]Evidence{{Claim: "c", Refs: []string{refKey, "", "", ""}}}},
		"refs of another type read as none": {
			`{"evidence":[{"claim":"c","refs":42}]}`, []Evidence{{Claim: "c"}}},
		"a claim that is not text is no claim": {
			`{"evidence":[{"tool":"t","claim":{"x":1},"refs":["a/001-t"]}]}`,
			[]Evidence{{Tool: "t", Refs: []string{refKey}}}},
		"an empty list": {`{"evidence":[]}`, []Evidence{}},
	}
	for name, c := range cases {
		got := readEvidence(t, c.raw)
		if len(got) == 0 && len(c.want) == 0 {
			continue
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %+v, want %+v", name, got, c.want)
		}
	}
}

func TestEvidenceWithAWrongTypeToolStillFailsAsItAlwaysDid(t *testing.T) {
	var d struct {
		Evidence []Evidence `json:"evidence"`
	}
	if err := json.Unmarshal([]byte(`{"evidence":[{"tool":5}]}`), &d); err == nil {
		t.Error("a tool that is not text was read before claims existed as an error; it must stay one")
	}
}

func TestWithoutClaimsIsTheEvidenceAsItWasBeforeClaimsExisted(t *testing.T) {
	in := []Evidence{
		{Tool: "t", Note: "n"},
		{Tool: "t2", Note: "n2", Claim: "c", Refs: []string{"a/001-t"}},
		{Claim: "only a claim", Refs: []string{"a/001-t"}},
		{Claim: "only a claim, no refs"},
		{},
	}
	want := []Evidence{{Tool: "t", Note: "n"}, {Tool: "t2", Note: "n2"}, {}, {}, {}}
	if got := WithoutClaims(in); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if got := WithoutClaims(nil); got != nil {
		t.Errorf("no evidence must stay none: %+v", got)
	}
}

func TestEvidenceOffTheWireCarriesNoClaimFieldsForAnOldEntry(t *testing.T) {
	b, err := json.Marshal([]Evidence{{Tool: "t", Note: "n"}})
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != `[{"tool":"t","note":"n"}]` {
		t.Errorf("an entry without a claim must marshal exactly as before: %s", b)
	}
}
