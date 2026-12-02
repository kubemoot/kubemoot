/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package ompi

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kubemoot/kubemoot/operator/pkg/crewmemory"
	"github.com/kubemoot/kubemoot/operator/pkg/crewscope"
	"github.com/kubemoot/kubemoot/operator/pkg/mootstore"
)

const credText = "Authorization: Bearer abcdefgh12345678"

// attrsOf are the attributes the agent runtime writes on a fact; learnedBy is left out when empty.
func attrsOf(topic, key, learnedBy string) map[string]string {
	attrs := map[string]string{"topic": topic, "key": key}
	if learnedBy != "" {
		attrs["learnedBy"] = learnedBy
	}
	return attrs
}

// storeFacts is what the store's export of a crew returns: a plain fact, one that holds a credential and
// one with no text.
func storeFacts() []mootstore.Fact {
	at := time.Date(2026, 10, 31, 9, 0, 0, 0, time.UTC)
	return []mootstore.Fact{
		{ID: pathGPU0, Text: "RTX 5090", Attributes: attrsOf(topicHardware, keyGPU0, "a"), CreatedAt: at, UpdatedAt: at},
		{ID: "ops/login", Text: credText, Attributes: attrsOf("ops", "login", ""), CreatedAt: at, UpdatedAt: at},
		{ID: "hardware/bad", Attributes: attrsOf(topicHardware, "bad", "")},
	}
}

func TestExportFilesWritesAValidDirectoryAndKeepsACredentialOut(t *testing.T) {
	scope, _ := crewscope.New("ns", "c")
	res := crewmemory.FromStore("ns", mootstore.ScopeCrew, "c", storeFacts())
	exp, files, err := ExportFiles(res, scope, true, Options{ExportedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if len(exp.Memories) != 1 || len(exp.Skipped) != 2 {
		t.Fatalf("memories = %d, skipped = %d, want 1 and 2", len(exp.Memories), len(exp.Skipped))
	}
	dir := filepath.Join(t.TempDir(), "memory")
	if err := Write(dir, files); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"manifest.json", "markdown/hardware/gpu0.md"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Errorf("missing %s: %v", f, err)
		}
	}
	for path, content := range files {
		if strings.Contains(string(content), "abcdefgh12345678") {
			t.Errorf("%s holds the credential", path)
		}
	}
}

func TestExportFilesWithAllowUnscreenedKeepsTheCredentialFact(t *testing.T) {
	scope, _ := crewscope.New("ns", "c")
	res := crewmemory.FromStore("ns", mootstore.ScopeCrew, "c", storeFacts()[1:2])
	exp, _, err := ExportFiles(res, scope, false, Options{ExportedAt: time.Now(), AllowUnscreened: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(exp.Memories) != 1 || len(exp.Skipped) != 0 {
		t.Errorf("memories = %d, skipped = %d, want 1 and 0", len(exp.Memories), len(exp.Skipped))
	}
}

func TestTheMootsExportIsNamedForTheMoot(t *testing.T) {
	scope := crewscope.Scope{Namespace: "ns"}
	res := crewmemory.FromStore("ns", mootstore.ScopeMoot, "", storeFacts()[:1])
	exp, _, err := ExportFiles(res, scope, false, Options{ExportedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if got := exp.Memories[0].Scope; len(got) != 1 || got[0] != "moot:ns" {
		t.Errorf("scope = %v", got)
	}
	if exp.Manifest.Extension.Store != "moot-store" || exp.Manifest.Extension.Crew != "" {
		t.Errorf("manifest = %+v", exp.Manifest.Extension)
	}
	if exp.Manifest.Origin == "" {
		t.Error("no origin")
	}
}

func TestAnUnreadableFactOfTheMootIsNamedWithoutACrew(t *testing.T) {
	scope := crewscope.Scope{Namespace: "ns"}
	res := crewmemory.FromStore("ns", mootstore.ScopeMoot, "", []mootstore.Fact{{ID: "x/token=AKIAIOSFODNN7EXAMPLE"}})
	exp, _, err := ExportFiles(res, scope, false, Options{ExportedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if len(exp.Skipped) != 1 || !strings.HasPrefix(exp.Skipped[0].Key, "ns.#") {
		t.Errorf("skipped = %+v", exp.Skipped)
	}
}

func personFact(principal, key, value string) crewmemory.Fact {
	f := fact("prefs", key, value)
	f.Principal = principal
	return f
}

func TestEachMemoryCarriesItsRealScope(t *testing.T) {
	exp := buildExport(t,
		fact("gpu", "rig0", "RTX 5090"),
		personFact("aaaa", "style", "short answers"),
	)
	scopes := map[string][]string{}
	for _, m := range exp.Memories {
		scopes[m.Title] = m.Scope
	}
	if got := scopes["gpu / rig0"]; len(got) != 1 || got[0] != "crew:crew-a/pilot" {
		t.Errorf("crew fact scope = %v", got)
	}
	if got := scopes["prefs / style"]; len(got) != 1 || got[0] != "person:crew-a/aaaa" {
		t.Errorf("person fact scope = %v", got)
	}
}

func TestACrewAndAPersonFactWithTheSameNameGetDistinctIdentifiersAndPaths(t *testing.T) {
	exp := buildExport(t,
		fact("prefs", "style", "crew"),
		personFact("aaaa", "style", "alice"),
		personFact("bbbb", "style", "bob"),
	)
	ids, paths := map[string]bool{}, map[string]bool{}
	for _, m := range exp.Memories {
		ids[m.Identifier], paths[m.Path] = true, true
	}
	if len(exp.Memories) != 3 || len(ids) != 3 || len(paths) != 3 {
		t.Errorf("%d memories, %d identifiers, %d paths", len(exp.Memories), len(ids), len(paths))
	}
}

func TestAPersonFactIsScreenedForCredentialsLikeAnyOther(t *testing.T) {
	exp := buildExport(t, personFact("aaaa", "token", "AKIAIOSFODNN7EXAMPLE secret"))
	if len(exp.Memories) != 0 || len(exp.Skipped) != 1 {
		t.Errorf("memories %d, skipped %d; want the fact left out", len(exp.Memories), len(exp.Skipped))
	}
}
