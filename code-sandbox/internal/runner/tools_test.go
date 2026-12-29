package runner

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const probeTool = "probe-tool"

// toolsDir makes a directory of executable scripts, each printing the given word.
func toolsDir(t *testing.T, says string, names ...string) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range names {
		script := []byte("#!/bin/sh\necho " + says + "\n")
		if err := os.WriteFile(filepath.Join(dir, name), script, 0o755); err != nil { //nolint:gosec // a test tool
			t.Fatal(err)
		}
	}
	return dir
}

func readerOver(t *testing.T, dirs ...string) *Runner {
	t.Helper()
	r := newRunner(t)
	r.Reader = &Reader{ToolsDir: strings.Join(dirs, string(os.PathListSeparator))}
	return r
}

func TestReaderCommandsAreSortedOnceEachAndPlain(t *testing.T) {
	first := toolsDir(t, "first", "yq", probeTool, "bad name", "semi;colon", "a_1.sh")
	second := toolsDir(t, "second", probeTool, "flux")
	if err := os.WriteFile(filepath.Join(first, "README"), []byte("not a program"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(first, "subdir"), 0o750); err != nil {
		t.Fatal(err)
	}
	got, err := readerOver(t, first, second).ReaderCommands()
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"a_1.sh", "flux", probeTool, "yq"}; !slices.Equal(got, want) {
		t.Errorf("commands = %v, want %v", got, want)
	}
}

func TestTheFirstToolsDirectoryWins(t *testing.T) {
	first, second := toolsDir(t, "first", probeTool), toolsDir(t, "second", probeTool, "only-second")
	for want, dirs := range map[string][]string{"first": {first, second}, "second": {second, first}} {
		res := execute(t, readerOver(t, dirs...), "bash", probeTool+"; only-second")
		if !strings.HasPrefix(res.Stdout, want) || !strings.Contains(res.Stdout, "second") {
			t.Errorf("order %s first: output %q (stderr %q)", want, res.Stdout, res.Stderr)
		}
	}
}

func TestReaderCommandsRefuseAnUnusableDirectory(t *testing.T) {
	good := toolsDir(t, "ok", probeTool)
	missing := filepath.Join(t.TempDir(), "absent")
	empty := t.TempDir()
	noProgram := t.TempDir()
	if err := os.WriteFile(filepath.Join(noProgram, "data"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, bad := range map[string]string{"missing": missing, "empty": empty, "no program": noProgram,
		"relative": "tools/bin"} {
		_, err := readerOver(t, good, bad).ReaderCommands()
		if err == nil || !strings.Contains(err.Error(), bad) {
			t.Errorf("%s directory: error %v does not name %s", name, err, bad)
		}
	}
	for _, list := range [][]string{{good, ""}, {"", good}} {
		if _, err := readerOver(t, list...).ReaderCommands(); err == nil {
			t.Errorf("%q: an empty element, the current directory, was accepted", list)
		}
	}
}

func TestReaderCommandsRefuseAHiddenDirectory(t *testing.T) {
	temp, workspace := t.TempDir(), toolsDir(t, "ok", probeTool)
	underTemp := filepath.Join(temp, "bin")
	if err := os.Mkdir(underTemp, 0o750); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(underTemp, link); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{temp, underTemp, link, workspace} {
		r := &Runner{TempDir: temp, WorkspaceDirs: []string{workspace}, Reader: &Reader{ToolsDir: dir},
			Remote: &recordingRemote{}}
		if _, err := r.ReaderCommands(); err == nil || !strings.Contains(err.Error(), "hidden") {
			t.Errorf("%s: %v", dir, err)
		}
	}
	here := &Runner{TempDir: temp, WorkspaceDirs: []string{workspace}, Reader: &Reader{ToolsDir: workspace}}
	if _, err := here.ReaderCommands(); err != nil {
		t.Errorf("programs that run here see every directory: %v", err)
	}
}

func TestTheDefaultTemporaryRootIsHidden(t *testing.T) {
	r := &Runner{Reader: &Reader{ToolsDir: toolsDir(t, "ok", probeTool)}, Remote: &recordingRemote{}}
	if _, err := r.ReaderCommands(); err == nil {
		t.Error("a directory under the default temporary root was accepted")
	}
}

func TestNoReaderModeHasNoCommands(t *testing.T) {
	for _, r := range []*Runner{{}, {Reader: &Reader{}}} {
		if got, err := r.ReaderCommands(); err != nil || len(got) != 0 {
			t.Errorf("commands = %v, %v", got, err)
		}
	}
}
