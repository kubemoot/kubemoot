package app

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestThePromptFilesLieBesideTheSystemPromptFile(t *testing.T) {
	dir := t.TempDir()
	d, err := promptsBeside(filepath.Join(dir, "system.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Text("absent.md"); err == nil || !strings.Contains(err.Error(), dir) {
		t.Fatalf("the files are read from %s: %v", dir, err)
	}
}

func TestAPolicyWithoutASystemPromptFileIsAnErrorNotTheWorkingDirectory(t *testing.T) {
	if _, err := promptsBeside(""); err == nil || !strings.Contains(err.Error(), "system prompt file") {
		t.Fatalf("an empty path must be refused: %v", err)
	}
}
