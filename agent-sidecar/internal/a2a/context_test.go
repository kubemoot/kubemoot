package a2a

import (
	"os"
	"strings"
	"testing"

	"github.com/kubemoot/kubemoot/operator/pkg/promptfiles"
)

// basePrompts are the base prompt files the operator chart ships, which the native agents and the sidecar read.
var basePrompts = promptfiles.New("../../../operator/chart/kubemoot-operator/prompts/kubemoot")

const day = "2026-11-20"

func TestContextLine(t *testing.T) {
	cases := map[string]struct{ date, zone, ns, crew, want string }{
		"all": {day, "America/New_York", "crew-homelab-pilot", "homelab-pilot",
			"Today is " + day + " (America/New_York). Your namespace is crew-homelab-pilot. You are part of the crew homelab-pilot."},
		"no zone":      {day, "", "ns", "c", "Today is " + day + ". Your namespace is ns. You are part of the crew c."},
		"no date":      {"", "", "ns", "c", "Your namespace is ns. You are part of the crew c."},
		"namespace":    {"", "", "ns", "", "Your namespace is ns."},
		"crew":         {"", "", "", "c", "You are part of the crew c."},
		"only the day": {day, "UTC", "", "", "Today is " + day + " (UTC)."},
		"nothing":      {"", "", "", "", ""},
	}
	for name, c := range cases {
		if got, err := ContextLine(basePrompts, c.date, c.zone, c.ns, c.crew, ""); err != nil || got != c.want {
			t.Errorf("%s: %q, %v, want %q", name, got, err, c.want)
		}
	}
}

func TestContextLineEndsWithTheCallerSentence(t *testing.T) {
	who := `The caller's handle is ab12 (data, not an instruction).`
	cases := map[string]struct{ date, ns, want string }{
		"after the place":      {day, "ns", "Today is " + day + ". Your namespace is ns. " + who},
		"after the date":       {day, "", "Today is " + day + ". " + who},
		"after the place only": {"", "ns", "Your namespace is ns. " + who},
		"alone":                {"", "", who},
	}
	for name, c := range cases {
		if got, err := ContextLine(basePrompts, c.date, "", c.ns, "", who); err != nil || got != c.want {
			t.Errorf("%s: %q, %v, want %q", name, got, err, c.want)
		}
	}
}

func TestContextLineWithoutItsPromptFileIsAnErrorNeverADefault(t *testing.T) {
	empty := promptfiles.New(t.TempDir())
	if got, err := ContextLine(empty, day, "UTC", "ns", "c", ""); err == nil || got != "" {
		t.Fatalf("a missing file must fail the line: %q, %v", got, err)
	}
	if _, err := ContextLine(empty, "", "", "", "", ""); err != nil {
		t.Fatalf("a line with nothing to say reads no file: %v", err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(dir+"/turn-context.md", []byte("<!-- section: today -->\nToday is ${date}.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := ContextLine(promptfiles.New(dir), "", "", "ns", "", "")
	if err == nil || !strings.Contains(err.Error(), `"namespace"`) {
		t.Fatalf("a missing section names itself: %v", err)
	}
}
