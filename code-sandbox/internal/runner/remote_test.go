package runner

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/kubemoot/kubemoot/code-sandbox/internal/confine"
)

func TestOneDirectoryAtTwoPathsIsCopiedOnce(t *testing.T) {
	one, other := t.TempDir(), t.TempDir()
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(one, alias); err != nil {
		t.Fatal(err)
	}
	views := []confine.Mount{{Path: one}, {Path: alias}, {Path: other}, {Path: "/does/not/exist"}}
	got := distinct(views)
	if len(got) != 3 || got[0].Path != one || got[1].Path != other || got[2].Path != "/does/not/exist" {
		t.Fatalf("got %+v", got)
	}
}
