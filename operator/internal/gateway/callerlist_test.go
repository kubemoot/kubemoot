package gateway

import (
	"bytes"
	"slices"
	"testing"
)

// The same callers must give the same bytes whatever order their folders came in, or the list would be
// rewritten and the gateway would read as not holding it.
func TestCallerListBytesDoNotDependOnFolderOrder(t *testing.T) {
	folders := []string{"crew-a/two/", "crew-a/one/", "crew-a/three/"}
	listOf := func(order []string) []byte {
		body, err := CallerListJSON(Input{Callers: []Caller{
			{Namespace: "crew-a", ServiceAccount: "agents", Folders: order}}})
		if err != nil {
			t.Fatal(err)
		}
		return body
	}
	reversed := slices.Clone(folders)
	slices.Reverse(reversed)

	first, second := listOf(folders), listOf(reversed)

	if !bytes.Equal(first, second) {
		t.Errorf("permuted folders give other bytes:\n%s\n%s", first, second)
	}
	if folders[0] != "crew-a/two/" {
		t.Errorf("the caller's own folders were reordered: %v", folders)
	}
}
