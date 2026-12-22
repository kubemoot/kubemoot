package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/kubemoot/kubemoot/code-sandbox/internal/runner"
)

func TestEnvInt(t *testing.T) {
	cases := map[string]int{"": 30, "45": 45, "0": 30, "-5": 30, "abc": 30}
	for value, want := range cases {
		t.Setenv("CODE_SANDBOX_TEST_INT", value)
		if got := envInt("CODE_SANDBOX_TEST_INT", 30); got != want {
			t.Errorf("envInt(%q) = %d, want %d", value, got, want)
		}
	}
}

func TestWorkspaceDirsFollowTheEnvironment(t *testing.T) {
	t.Setenv("WORKSPACE_DIR", "")
	t.Setenv("ARTIFACT_DIR", "")
	if got := workspaceDirs(); len(got) != 2 || got[0] != "/kubemoot/workspace" || got[1] != "/artifacts" {
		t.Errorf("default = %v", got)
	}
	t.Setenv("ARTIFACT_DIR", "/old")
	if got := workspaceDirs(); got[0] != "/old" {
		t.Errorf("the old variable name = %v", got)
	}
	t.Setenv("WORKSPACE_DIR", "/artifacts")
	if got := workspaceDirs(); len(got) != 1 || got[0] != "/artifacts" {
		t.Errorf("legacy path named once = %v", got)
	}
}

func TestParseMode(t *testing.T) {
	cases := map[string]bool{"": false, "compute": false, "reader": true}
	for value, want := range cases {
		got, err := parseMode(value)
		if err != nil || got != want {
			t.Errorf("parseMode(%q) = %v, %v; want %v", value, got, err, want)
		}
	}
	for _, bad := range []string{"Reader", "write", "off"} {
		if _, err := parseMode(bad); err == nil {
			t.Errorf("parseMode(%q) did not fail", bad)
		}
	}
}

func TestReaderConfig(t *testing.T) {
	t.Setenv("SANDBOX_TOOLS_DIR", "")
	t.Setenv("SANDBOX_READER_ENV", "")
	if readerConfig(false) != nil {
		t.Fatal("compute mode has a reader config")
	}
	if got := readerConfig(true); got.ToolsDir != "/workspace/reader-bin" || len(got.Env) != 0 {
		t.Errorf("default reader config = %+v", got)
	}
	t.Setenv("SANDBOX_TOOLS_DIR", "/opt/tools")
	t.Setenv("SANDBOX_READER_ENV", "LOKI_URL,TEMPO_URL")
	got := readerConfig(true)
	if got.ToolsDir != "/opt/tools" || !slices.Equal(got.Env, []string{"LOKI_URL", "TEMPO_URL"}) {
		t.Errorf("configured reader config = %+v", got)
	}
}

func TestReaderSetupValidatesNames(t *testing.T) {
	t.Setenv("SANDBOX_READER_ENV", "LOKI_URL,PATH")
	if _, _, err := readerSetup("reader"); err == nil {
		t.Fatal("a base variable in SANDBOX_READER_ENV passed")
	}
	if _, rc, err := readerSetup("compute"); err != nil || rc != nil {
		t.Fatalf("compute mode ignores the reader variables: %v %v", rc, err)
	}
	t.Setenv("SANDBOX_READER_ENV", "LOKI_URL")
	if reader, rc, err := readerSetup("reader"); err != nil || !reader || rc == nil {
		t.Fatalf("valid reader setup: %v %v %v", reader, rc, err)
	}
	if _, _, err := readerSetup("write"); err == nil {
		t.Fatal("a bad mode passed")
	}
}

func TestToolCommandsAreThoseOfTheToolsDirectories(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "flux"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	r := &runner.Runner{Unconfined: true, Reader: &runner.Reader{ToolsDir: dir}}
	if got := toolCommands(r); !slices.Equal(got, []string{"flux"}) {
		t.Errorf("reader commands = %v", got)
	}
	if got := toolCommands(&runner.Runner{}); len(got) != 0 {
		t.Errorf("a compute server lists commands: %v", got)
	}
}
