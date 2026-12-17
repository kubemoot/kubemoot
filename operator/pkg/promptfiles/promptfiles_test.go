package promptfiles

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestSectionAndRenderFillPlaceholdersInOnePass(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "a.md", "---\nname: a\n---\n\n<!-- section: one -->\nHello ${who}, ${missing}.\n\n<!-- section: two -->\nSecond\n")
	d := New(dir)

	got, err := d.Render("a.md", "one", map[string]string{"who": "${missing}"})
	if err != nil || got != "Hello ${missing}, ${missing}." {
		t.Fatalf("got %q, %v", got, err)
	}
	if got, _ := d.Section("a.md", "two"); got != "Second" {
		t.Fatalf("got %q", got)
	}
}

func TestAMissingFileOrSectionIsAnErrorNeverADefault(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "a.md", "<!-- section: one -->\nx\n")
	d := New(dir)

	if _, err := d.Text("absent.md"); err == nil || !strings.Contains(err.Error(), "absent.md") {
		t.Fatalf("a missing file must name itself: %v", err)
	}
	if _, err := d.Section("a.md", "nope"); err == nil || !strings.Contains(err.Error(), `"nope"`) {
		t.Fatalf("a missing section must name itself: %v", err)
	}
	if _, err := d.Render("absent.md", "one", nil); err == nil {
		t.Fatal("render of a missing file must fail")
	}
}

func TestTextStripsFrontmatterOnlyWhenItOpensTheFile(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "plain.md", "\n\nbody --- not frontmatter\n")
	write(t, dir, "open.md", "---\nunterminated\nbody")
	d := New(dir)

	if got, _ := d.Text("plain.md"); got != "body --- not frontmatter" {
		t.Fatalf("got %q", got)
	}
	if got, _ := d.Text("open.md"); !strings.HasPrefix(got, "---") {
		t.Fatalf("an unterminated frontmatter is left as written: %q", got)
	}
}

func TestAFileNameCannotLeaveTheDirectory(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "inside")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, base, "outside.md", "secret")
	if _, err := New(dir).Text("../outside.md"); err == nil {
		t.Fatal("a path is cut to its file name, so a file outside the directory is not found")
	}
}

// TestTheSharedFixtureGivesTheAnswersTheJavaReaderGives holds the cases the Java PromptFiles test
// reads from the same files, so the two readers cannot drift apart.
func TestTheSharedFixtureGivesTheAnswersTheJavaReaderGives(t *testing.T) {
	d := New(filepath.Join("testdata", "shared"))
	raw, err := os.ReadFile(filepath.Join("testdata", "shared", "cases.txt"))
	if err != nil {
		t.Fatal(err)
	}
	ran := 0
	for _, line := range strings.Split(string(raw), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.Split(line, "|")
		ran++
		var got string
		var err error
		switch parts[0] {
		case "section":
			got, err = d.Section("sample.md", parts[1])
		case "render":
			got, err = d.Render("sample.md", parts[1], values(parts[2]))
		default:
			t.Fatalf("unknown case kind in %q", line)
		}
		want := strings.ReplaceAll(parts[len(parts)-1], `\n`, "\n")
		if err != nil || got != want {
			t.Errorf("%s: got %q, %v; want %q", line, got, err, want)
		}
	}
	if ran == 0 {
		t.Fatal("the shared fixture holds no cases")
	}
}

func values(spec string) map[string]string {
	out := map[string]string{}
	for _, pair := range strings.Split(spec, ",") {
		if k, v, ok := strings.Cut(pair, "="); ok {
			out[k] = v
		}
	}
	return out
}
