package runner

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// plainName is a command name that is listed to a model: letters, digits, dot, underscore and hyphen. A
// file of any other name still runs, but its name is not put into a model's context.
var plainName = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// ReaderCommands are the commands of the reader's tools directories, sorted, each name once. It refuses
// a directory that would leave programs without the tools asked for: a relative path, one that the
// runner container hides from programs, one that is missing, or one that holds no executable file. Without
// reader mode or tools directories there are no commands.
func (r *Runner) ReaderCommands() ([]string, error) {
	if r.Reader == nil {
		return nil, nil
	}
	var names []string
	for _, dir := range filepath.SplitList(r.Reader.ToolsDir) {
		found, err := r.commandsIn(dir)
		if err != nil {
			return nil, err
		}
		names = append(names, found...)
	}
	slices.Sort(names)
	return slices.DeleteFunc(slices.Compact(names), func(n string) bool { return !plainName.MatchString(n) }), nil
}

// commandsIn are the names of the executable files of one tools directory.
func (r *Runner) commandsIn(dir string) ([]string, error) {
	if !filepath.IsAbs(dir) {
		return nil, fmt.Errorf("the tools directory %q is not an absolute path", dir)
	}
	if hidden := r.hiddenUnder(dir); hidden != "" {
		return nil, fmt.Errorf("the tools directory %s is under %s, which is hidden from programs", dir, hidden)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("the tools directory %s cannot be read: %w", dir, err)
	}
	var names []string
	for _, e := range entries {
		if _, err := exec.LookPath(filepath.Join(dir, e.Name())); err == nil {
			names = append(names, e.Name())
		}
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("the tools directory %s holds no executable file", dir)
	}
	return names, nil
}

// hiddenUnder is the directory the runner container replaces that dir is in, or "" when a program sees
// dir: the temporary root (the runner has its own, empty one) and the workspace directories. A program
// that runs in this container sees every directory.
func (r *Runner) hiddenUnder(dir string) string {
	if r.Remote == nil {
		return ""
	}
	temp := r.TempDir
	if temp == "" {
		temp = os.TempDir()
	}
	for _, root := range append([]string{temp}, r.WorkspaceDirs...) {
		if within(resolved(dir), resolved(root)) {
			return root
		}
	}
	return ""
}

// resolved is the path with its links followed, or the cleaned path when it cannot be resolved.
func resolved(path string) string {
	if followed, err := filepath.EvalSymlinks(path); err == nil {
		return followed
	}
	return filepath.Clean(path)
}

// within reports whether path is root or below it.
func within(path, root string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
