/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package ompi

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kubemoot/kubemoot/operator/pkg/crewmemory"
	"github.com/kubemoot/kubemoot/operator/pkg/crewscope"
	"github.com/kubemoot/kubemoot/operator/pkg/mootstore"
)

// These are the compliance tests of the memory export. They are pinned to one version of the Open Memory
// Protocol (OMPI) working spec, so the feature cannot be broken, loosened or removed without a failing
// test, and so a move of the spec shows here first: update SpecVersion, SpecCommit, the schemas and the
// fixtures together, then these constants.
const (
	pinnedSpecVersion = "0.6"
	pinnedSpecCommit  = "5fd045c5a492fd51aca4a65cdf817d5a9f37c8a1"
)

// specFields is the spec's field tables as data (testdata/spec-v0.6-fields.json): the memory object's
// fields (section 1.3) plus Kubemoot's extension, the minimal profile every memory carries (section
// 3.7), the manifest's fields (Notes D.1), the selections it may declare and the kinds of contributor.
type specFields struct {
	SpecVersion            string   `json:"specVersion"`
	MemoryFields           []string `json:"memoryFields"`
	RequiredMemoryFields   []string `json:"requiredMemoryFields"`
	ManifestFields         []string `json:"manifestFields"`
	RequiredManifestFields []string `json:"requiredManifestFields"`
	Selections             []string `json:"selections"`
	ContributorKinds       []string `json:"contributorKinds"`
}

func loadSpecFields(t *testing.T) specFields {
	t.Helper()
	var f specFields
	if err := json.Unmarshal(readTestdata(t, "spec-v0.6-fields.json"), &f); err != nil {
		t.Fatal(err)
	}
	return f
}

const (
	attrKey      = "key"
	attrTopic    = "topic"
	complianceNS = "team"
	kindAgent    = "agent"
	kindHuman    = "human"
	writerName   = "scout"
	gpuTitle     = "hardware / gpu0"
	policyText   = "ops / policy"
	vlanTitle    = "net / vlan"
	personID     = "0123456789abcdef0123456789abcdef"
)

func TestTheComplianceTestsArePinnedToTheSpecVersionTheExporterFollows(t *testing.T) {
	if loadSpecFields(t).SpecVersion != pinnedSpecVersion {
		t.Fatalf("the field tables are not those of spec %s", pinnedSpecVersion)
	}
	if SpecVersion != pinnedSpecVersion || SpecCommit != pinnedSpecCommit {
		t.Fatalf("the exporter follows %s at %s, the compliance tests are pinned to %s at %s: move them together with the schemas and fixtures",
			SpecVersion, SpecCommit, pinnedSpecVersion, pinnedSpecCommit)
	}
	readme := string(readTestdata(t, "README.md"))
	if !strings.Contains(readme, "v"+pinnedSpecVersion) {
		t.Errorf("the fixtures do not say which spec version they are from")
	}
}

func TestTheSpecsOwnExamplesStayValid(t *testing.T) {
	for name, validate := range map[string]func([]byte) error{
		"appendix-a-memory.json": ValidateMemory, "appendix-b-memory.json": ValidateMemory,
		"appendix-a-manifest.json": ValidateManifest,
	} {
		if err := validate(readTestdata(t, name)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// complianceFacts is what the store exports for a crew: a fact that expires and one that does not, one an
// agent wrote and one an administrator wrote, and one with no writer.
func complianceFacts() []mootstore.Fact {
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	expires := at.Add(90 * 24 * time.Hour)
	return []mootstore.Fact{
		{ID: "hardware/gpu0", Text: "RTX 5090", CreatedAt: at, UpdatedAt: at, UsedAt: at, ExpiresAt: &expires,
			Attributes: map[string]string{attrTopic: "hardware", attrKey: "gpu0", "learnedBy": writerName}},
		{ID: "ops/policy", Text: "restores are tested monthly", CreatedAt: at, UpdatedAt: at,
			Attributes: map[string]string{attrTopic: "ops", attrKey: "policy", "learnedBy": administrator,
				crewmemory.AttrWriterKind: crewmemory.WriterKindHuman}},
		{ID: "net/vlan", Text: "VLAN 50", CreatedAt: at, UpdatedAt: at},
	}
}

func complianceExports(t *testing.T) map[string]Export {
	t.Helper()
	exportedAt := time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC)
	out := map[string]Export{}
	for name, c := range map[string]struct {
		kind, ref string
		scope     crewscope.Scope
	}{
		mootstore.ScopeCrew:   {mootstore.ScopeCrew, "pilot", crewscope.Scope{Namespace: complianceNS, Crew: "pilot"}},
		mootstore.ScopeMoot:   {mootstore.ScopeMoot, "", crewscope.Scope{Namespace: complianceNS}},
		mootstore.ScopePerson: {mootstore.ScopePerson, personID, crewscope.Scope{Namespace: complianceNS}},
	} {
		res := crewmemory.FromStore(complianceNS, c.kind, c.ref, complianceFacts())
		exp, err := Build(c.scope, res, Options{ExportedAt: exportedAt})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		out[name] = exp
	}
	return out
}

// Every object of every scope's export, and the manifest, conforms to the schema, carries the minimal
// profile and only fields the spec names.
func TestEveryExportedObjectAndTheManifestConformToTheSpec(t *testing.T) {
	spec := loadSpecFields(t)
	for name, exp := range complianceExports(t) {
		files, err := Files(exp, false)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(exp.Memories) != 3 {
			t.Fatalf("%s: %d memories", name, len(exp.Memories))
		}
		checkManifest(t, name, files[ManifestFile], spec)
		for rel, data := range files {
			if !strings.HasPrefix(rel, MemoriesDir+"/") {
				continue
			}
			if err := ValidateMemory(data); err != nil {
				t.Errorf("%s %s: %v", name, rel, err)
			}
			checkFields(t, name+" "+rel, data, spec.MemoryFields, spec.RequiredMemoryFields)
		}
	}
}

func checkManifest(t *testing.T, name string, manifest []byte, spec specFields) {
	t.Helper()
	if manifest == nil {
		t.Fatalf("%s: no manifest", name)
	}
	if err := ValidateManifest(manifest); err != nil {
		t.Errorf("%s manifest: %v", name, err)
	}
	checkFields(t, name+" manifest", manifest, spec.ManifestFields, spec.RequiredManifestFields)
	var m Manifest
	if err := json.Unmarshal(manifest, &m); err != nil {
		t.Fatal(err)
	}
	if m.ProtocolVersion != pinnedSpecVersion || !slices.Contains(spec.Selections, m.Selection) {
		t.Errorf("%s manifest: %+v", name, m)
	}
}

func checkFields(t *testing.T, what string, data []byte, allowed, required []string) {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("%s: %v", what, err)
	}
	for k := range doc {
		if !slices.Contains(allowed, k) {
			t.Errorf("%s has %q, which the spec's field table does not name", what, k)
		}
	}
	for _, k := range required {
		if _, ok := doc[k]; !ok {
			t.Errorf("%s lacks %q", what, k)
		}
	}
}

func memoriesByTitle(exp Export) map[string]Memory {
	out := map[string]Memory{}
	for _, m := range exp.Memories {
		out[m.Title] = m
	}
	return out
}

// valid_until is where the fact expires, and only there.
func TestAFactThatExpiresCarriesValidUntilAndOneThatDoesNotCarriesNone(t *testing.T) {
	for name, exp := range complianceExports(t) {
		by := memoriesByTitle(exp)
		if got := by[gpuTitle].ValidUntil; got != "2027-03-01T09:00:00Z" {
			t.Errorf("%s: valid_until = %q, want the fact's expiry", name, got)
		}
		for _, title := range []string{policyText, vlanTitle} {
			if by[title].ValidUntil != "" {
				t.Errorf("%s: %s has valid_until %q though it never expires", name, title, by[title].ValidUntil)
			}
		}
	}
}

// Provenance names a writer by a pseudonymous id and a kind the spec allows: an agent by its name, a hand
// edit by its role. It never carries a person's name, and a fact with no writer carries none.
func TestProvenanceIsPseudonymousAndOfAKindTheSpecAllows(t *testing.T) {
	spec := loadSpecFields(t)
	for name, exp := range complianceExports(t) {
		by := memoriesByTitle(exp)
		checkWriter(t, name+" agent", by[gpuTitle].Provenance, writerName, kindAgent)
		checkWriter(t, name+" administrator", by[policyText].Provenance, administrator, kindHuman)
		if p := by[vlanTitle].Provenance; p != nil {
			t.Errorf("%s: a fact with no writer names one: %+v", name, p)
		}
		for _, m := range exp.Memories {
			checkContributors(t, name, m, spec)
		}
	}
}

func checkWriter(t *testing.T, what string, got []Contributor, id, kind string) {
	t.Helper()
	if len(got) != 1 || got[0].ID != id || got[0].Kind != kind || got[0].Contribution != "authored" {
		t.Errorf("%s provenance %+v, want %s %s authored", what, got, kind, id)
	}
}

func checkContributors(t *testing.T, name string, m Memory, spec specFields) {
	t.Helper()
	for _, c := range m.Provenance {
		if c.ID == "" || !slices.Contains(spec.ContributorKinds, c.Kind) {
			t.Errorf("%s: contributor %+v is not a spec contributor", name, c)
		}
	}
}

// The scope the export carries is the one the facts have: a person's export names the person by the
// pseudonymous id the door gave them, and never mixes another scope in.
func TestEachScopeIsNamedByItsOwnTagAndIdentifiersAreStable(t *testing.T) {
	exps := complianceExports(t)
	want := map[string]string{
		mootstore.ScopeCrew: "crew:team/pilot", mootstore.ScopeMoot: "moot:team", mootstore.ScopePerson: "person:team/" + personID,
	}
	ids := map[string]string{}
	for name, exp := range exps {
		for _, m := range exp.Memories {
			if len(m.Scope) != 1 || m.Scope[0] != want[name] {
				t.Errorf("%s: scope %v, want [%s]", name, m.Scope, want[name])
			}
			if other, dup := ids[m.Identifier]; dup {
				t.Errorf("%s and %s share identifier %s: scopes must not collide", name, other, m.Identifier)
			}
			ids[m.Identifier] = name
		}
	}
	again := complianceExports(t)
	for name, exp := range again {
		if !slices.Equal(identifiersOf(exp), identifiersOf(exps[name])) {
			t.Errorf("%s: identifiers change between exports", name)
		}
	}
}

func identifiersOf(exp Export) []string {
	out := make([]string, 0, len(exp.Memories))
	for _, m := range exp.Memories {
		out = append(out, m.Identifier)
	}
	slices.Sort(out)
	return out
}

// A person's id is 32 hex characters (the door's keyed hash). The screen that keeps a credential out of an
// export must not take it for one, or a person's own export would be empty.
func TestAPersonsExportIsNotEmptiedByTheirOwnPseudonymousId(t *testing.T) {
	exp := complianceExports(t)[mootstore.ScopePerson]
	if len(exp.Memories) != 3 || len(exp.Skipped) != 0 {
		t.Fatalf("memories %d, skipped %+v", len(exp.Memories), exp.Skipped)
	}
}
