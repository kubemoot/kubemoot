package bus

import (
	"encoding/json"
	"os"
	"regexp"
	"testing"
)

// The runtime and the door compute one digest of a person; both read these vectors.
func TestRequesterDigestMatchesTheSharedVectors(t *testing.T) {
	data, err := os.ReadFile("vectors/requester-digest.json")
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Vectors []struct{ PersonID, Digest string } `json:"vectors"`
	}
	if err := json.Unmarshal(data, &f); err != nil || len(f.Vectors) == 0 {
		t.Fatalf("vectors: %v (%d)", err, len(f.Vectors))
	}
	shape := regexp.MustCompile(`^[0-9a-f]{64}$`)
	for _, v := range f.Vectors {
		got := RequesterDigest(v.PersonID)
		if got != v.Digest || !shape.MatchString(got) {
			t.Errorf("%q: %s, want %s", v.PersonID, got, v.Digest)
		}
	}
	if RequesterDigest("") == RequesterDigest("x") {
		t.Error("two ids share a digest")
	}
}
