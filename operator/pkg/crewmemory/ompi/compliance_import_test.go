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
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/kubemoot/kubemoot/operator/pkg/mootstore"
)

// These are the compliance tests of the memory import. They are pinned to the same spec version as the
// export's (compliance_test.go): the spec's own examples are the fixtures, and an import of an export of
// Kubemoot's own gives back the same facts. A change of the spec moves both together.

// importNow is the time the import's valid_until is judged against: before the fixtures' expiry.
var importNow = time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

const (
	appendixAIdentifier = "9b2e7c14-3f6a-4d1e-8a5b-2c7f9e0d4b31"
	objectTemplate      = `{"identifier":%q,"media_type":"text/plain","created_at":"2026-12-01T09:00:00Z","body":%q%s}`
)

func memoryJSON(identifier, body, extra string) []byte {
	if extra != "" {
		extra = "," + extra
	}
	return []byte(fmt.Sprintf(objectTemplate, identifier, body, extra))
}

func bundleOfObjects(t *testing.T, objects ...[]byte) Bundle {
	t.Helper()
	parts := make([]string, 0, len(objects))
	for _, o := range objects {
		parts = append(parts, string(o))
	}
	b, err := ParseBundle([]byte("[" + strings.Join(parts, ",") + "]"))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func planOf(t *testing.T, peopleKept bool, objects ...[]byte) Plan {
	t.Helper()
	return PlanImport(bundleOfObjects(t, objects...), ImportOptions{PeopleKept: peopleKept, Now: importNow})
}

func refusal(t *testing.T, p Planned, want string) {
	t.Helper()
	if p.Fact != nil || !strings.Contains(p.Reason, want) {
		t.Errorf("%s: fact %v, reason %q, want a refusal naming %q", p.Identifier, p.Fact, p.Reason, want)
	}
}

func TestTheSpecsOwnExamplesImport(t *testing.T) {
	// Appendix B, the smallest conforming memory, is imported as a fact of a foreign topic.
	plan := planOf(t, false, readTestdata(t, "appendix-b-memory.json"))
	if len(plan.Objects) != 1 || plan.Objects[0].Fact == nil {
		t.Fatalf("plan %+v", plan)
	}
	f := plan.Objects[0].Fact
	if f.ID != "imported/MEMORY.md" || f.Text != "The user prefers concise answers." {
		t.Errorf("fact %+v", f)
	}
	if f.Attributes[AttrOMPIIdentifier] != "MEMORY.md" || f.Attributes[AttrImported] != "ompi" {
		t.Errorf("attributes %v keep the origin's identifier and say the fact was imported", f.Attributes)
	}
}

func TestTheSpecsFirstExampleNamesAPersonAndIsRefusedOrKeptAsAPseudonym(t *testing.T) {
	// Appendix A names a person (user:jordan) as a contributor: a Moot that keeps nothing about people
	// refuses it, and one that does keeps only a pseudonymous id.
	example := readTestdata(t, "appendix-a-memory.json")
	refusal(t, planOf(t, false, example).Objects[0], "people")
	kept := planOf(t, true, example).Objects[0]
	if kept.Fact == nil || kept.Fact.ID != "imported/"+appendixAIdentifier {
		t.Fatalf("with people on: %+v", kept)
	}
	if w := kept.Fact.Attributes[AttrImportedWriter]; w != "agent-notes-assistant" {
		t.Errorf("claimed writer = %q, want the agent that authored it", w)
	}
	if w := kept.Fact.Attributes[AttrLearnedBy]; w != administrator {
		t.Errorf("learnedBy = %q: an import is never taken for an agent's own memory", w)
	}
}

func TestTheSpecsOwnManifestExampleIsReadAndImportsNothing(t *testing.T) {
	b, err := ParseBundle(readTestdata(t, "appendix-a-manifest.json"))
	if err != nil || b.Manifest == nil || b.Objects() != 0 {
		t.Fatalf("%+v %v", b, err)
	}
	if plan := PlanImport(b, ImportOptions{}); len(plan.Objects) != 0 || plan.Tombstones != 0 {
		t.Errorf("plan %+v", plan)
	}
}

func TestAnImportRefusesWhatTheSpecRequires(t *testing.T) {
	for name, object := range map[string]string{
		"no identifier": `{"media_type":"text/plain","created_at":"2026-12-01T09:00:00Z","body":"x"}`,
		"no media_type": `{"identifier":"a","created_at":"2026-12-01T09:00:00Z","body":"x"}`,
		"no created_at": `{"identifier":"a","media_type":"text/plain","body":"x"}`,
		"no body":       `{"identifier":"a","media_type":"text/plain","created_at":"2026-12-01T09:00:00Z"}`,
		"a bad time":    `{"identifier":"a","media_type":"text/plain","created_at":"yesterday","body":"x"}`,
		"a bad kind":    `{"identifier":"a","media_type":"text/plain","created_at":"2026-12-01T09:00:00Z","body":"x","provenance":[{"id":"z","kind":"robot"}]}`,
		"not an object": `"just text"`,
	} {
		plan := planOf(t, true, []byte(object))
		if len(plan.Objects) != 1 {
			t.Fatalf("%s: %+v", name, plan)
		}
		refusal(t, plan.Objects[0], "invalid")
	}
}

func TestAnImportRefusesWhatTheMootsDataRuleOrItsMemoryRefuses(t *testing.T) {
	cases := map[string]struct {
		object []byte
		want   string
	}{
		"a credential": {memoryJSON("c1", "the token is Bearer abcdefghijklmnopqrstuvwxyz0123456789", ""), "credential"},
		"a person's":   {memoryJSON("p1", "x", `"scope":["person:team/0123456789abcdef0123456789abcdef"]`), "scope"},
		"not text":     {[]byte(`{"identifier":"i1","media_type":"image/png","created_at":"2026-12-01T09:00:00Z","body":"aGk="}`), "media_type"},
		"empty":        {memoryJSON("e1", "   ", ""), "no text"},
		"too long":     {memoryJSON("l1", strings.Repeat("a", MaxFactText+1), ""), "body"},
		"expired":      {memoryJSON("x1", "old", `"valid_until":"2026-12-01T00:00:00Z"`), "expired"},
		"a person ":    {memoryJSON("h1", "x", `"provenance":[{"id":"user:sam","kind":"human"}]`), "people"},
	}
	for name, c := range cases {
		plan := planOf(t, false, c.object)
		if len(plan.Objects) != 1 {
			t.Fatalf("%s: %+v", name, plan)
		}
		refusal(t, plan.Objects[0], c.want)
		if strings.Contains(plan.Objects[0].Reason, "abcdefghijklmnop") {
			t.Errorf("%s: the reason repeats the credential: %q", name, plan.Objects[0].Reason)
		}
	}
}

func TestAForgottenIdentifierIsNotRestored(t *testing.T) {
	tombstone := []byte(`{"identifier":"gone","stub":true,"forgotten_at":"2026-11-30T10:00:00Z"}`)
	live := memoryJSON("gone", "an older copy", "")
	kept := memoryJSON("stays", "unrelated", "")
	for _, order := range [][][]byte{{tombstone, live, kept}, {live, tombstone, kept}} {
		plan := planOf(t, true, order...)
		if plan.Tombstones != 1 || len(plan.Objects) != 2 {
			t.Fatalf("plan %+v", plan)
		}
		for _, p := range plan.Objects {
			switch p.Identifier {
			case "gone":
				refusal(t, p, "forgotten")
			case "stays":
				if p.Fact == nil {
					t.Errorf("an unrelated memory was refused: %+v", p)
				}
			}
		}
	}
	// A tombstone is not a memory: it carries no content and is never written.
	for _, p := range planOf(t, true, tombstone).Objects {
		t.Errorf("a tombstone planned %+v", p)
	}
}

func TestATombstoneNeedsAnIdentifierAndATime(t *testing.T) {
	plan := planOf(t, true,
		[]byte(`{"stub":true,"forgotten_at":"2026-11-30T10:00:00Z"}`),
		[]byte(`{"identifier":"x","stub":true,"forgotten_at":"soon"}`))
	if plan.Tombstones != 0 || len(plan.Objects) != 2 {
		t.Fatalf("plan %+v", plan)
	}
	for _, p := range plan.Objects {
		refusal(t, p, "invalid")
	}
}

func TestDuplicatesWithinOneImportAreRefused(t *testing.T) {
	plan := planOf(t, true,
		memoryJSON("same", "one", ""), memoryJSON("same", "two", ""),
		memoryJSON("a", "x", `"x-kubemoot":{"topic":"ops","key":"policy"}`),
		memoryJSON("b", "y", `"x-kubemoot":{"topic":"ops","key":"policy"}`))
	refused := 0
	for _, p := range plan.Objects {
		if p.Fact == nil {
			refused++
			refusal(t, p, "duplicate")
		}
	}
	if refused != 2 {
		t.Errorf("refused %d, want the second of each pair: %+v", refused, plan.Objects)
	}
}

func TestProvenanceIsKeptOnlyAsPseudonymousIds(t *testing.T) {
	p := planOf(t, true, memoryJSON("w1", "x", `"provenance":[{"id":"user:Jordan Smith","kind":"human","contribution":"authored"}]`)).Objects[0]
	got := p.Fact.Attributes[AttrImportedWriter]
	if !strings.HasPrefix(got, HumanPseudonymPrefix) || strings.Contains(strings.ToLower(got), "jordan") {
		t.Errorf("a person's writer = %q, want a pseudonym", got)
	}
	again := planOf(t, true, memoryJSON("w2", "y", `"provenance":[{"id":"user:Jordan Smith","kind":"human","contribution":"authored"}]`)).Objects[0]
	if again.Fact.Attributes[AttrImportedWriter] != got {
		t.Error("the same person gets another pseudonym")
	}
	admin := planOf(t, false, memoryJSON("w3", "z", `"provenance":[{"id":"administrator","kind":"human","contribution":"authored"}]`)).Objects[0]
	if admin.Fact == nil || admin.Fact.Attributes[AttrImportedWriter] != "administrator" {
		t.Errorf("the administrator role is not a person: %+v", admin)
	}
	none := planOf(t, false, memoryJSON("w4", "z", "")).Objects[0]
	if _, has := none.Fact.Attributes[AttrImportedWriter]; has {
		t.Error("a memory with no provenance was given a writer")
	}
}

// Section 3.5.5: an import must not fail because of a dangling reference. Links and evidence that point at
// nothing this importer holds are not carried (the Moot's store has no place for them), and never refuse
// the memory.
func TestADanglingReferenceNeverRefusesAMemory(t *testing.T) {
	object := memoryJSON("dangling", "a fact with references", `"links":[{"target":"no-such-memory","rel":"supersedes","version":1}],`+
		`"evidence":[{"ref":"transcripts/gone#turn-3","dangling":true},"https://example.invalid/missing"]`)
	p := planOf(t, false, object).Objects[0]
	if p.Fact == nil {
		t.Fatalf("a dangling reference refused the memory: %+v", p)
	}
}

// An identifier is echoed in the receipt, so one that holds a credential, or is long, is never shown.
func TestAnIdentifierThatHoldsACredentialIsNeverEchoed(t *testing.T) {
	secret := "Bearer abcdefghijklmnopqrstuvwxyz0123456789"
	plan := planOf(t, false, memoryJSON(secret, "fine", ""), memoryJSON(strings.Repeat("a", maxIdentifierLen+1), "x", ""))
	for _, p := range plan.Objects {
		if strings.Contains(p.Identifier, "abcdefghijklmnop") || len(p.Identifier) > maxIdentifierLen {
			t.Errorf("the receipt shows %q", p.Identifier)
		}
		if p.Fact != nil && p.Fact.Attributes[AttrOMPIIdentifier] != "" {
			t.Errorf("a label carries the identifier: %v", p.Fact.Attributes)
		}
	}
	refusal(t, plan.Objects[1], "identifier")
}

func TestABriefReasonIsRedactedOneLineAndCutAtACharacter(t *testing.T) {
	got := Brief("line one\nline two Bearer abcdefghijklmnopqrstuvwxyz0123456789 " + strings.Repeat("e\u00e9", 200))
	if strings.Contains(got, "\n") || strings.Contains(got, "abcdefghijklmnop") || !utf8.ValidString(got) || len(got) > maxReasonLen+3 {
		t.Errorf("Brief = %q", got)
	}
}

func TestParseBundleRefusesWhatIsNotAnExport(t *testing.T) {
	for name, data := range map[string]string{
		"text":                 "hello",
		"a number":             "3",
		"an object of nothing": `{"x":1}`,
		"memories not a list":  `{"memories":3}`,
		"a bad manifest":       `{"manifest":{"origin":"x"},"memories":[]}`,
		"a broken zip":         "PK\x03\x04garbage",
	} {
		if _, err := ParseBundle([]byte(data)); err == nil {
			t.Errorf("%s was read as an export", name)
		}
	}
	future := `{"protocol_version":"9.0","profiles":["minimal"],"origin":"o","exported_at":"2026-12-01T00:00:00Z","selection":"snapshot","intent":"copy","media_types":["text/plain"]}`
	if _, err := ParseBundle([]byte(future)); !errors.Is(err, ErrUnsupportedVersion) {
		t.Errorf("a future protocol version: %v", err)
	}
}

func TestAZipWithoutAManifestOrAboveTheLimitIsRefused(t *testing.T) {
	zip, err := Archive(map[string][]byte{"memories/a.json": memoryJSON("a", "x", "")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseBundle(zip); err == nil || !strings.Contains(err.Error(), ManifestFile) {
		t.Errorf("a zip with no manifest: %v", err)
	}
	many := make([]any, MaxObjects+1)
	for i := range many {
		many[i] = map[string]string{fieldIdentifier: fmt.Sprint(i)}
	}
	raw, _ := json.Marshal(many)
	if _, err := ParseBundle(raw); !errors.Is(err, ErrTooLarge) {
		t.Errorf("more than a scope can keep: %v", err)
	}
	huge := map[string][]byte{ManifestFile: readTestdata(t, "appendix-a-manifest.json"), "memories/big.json": make([]byte, MaxUnpacked+1)}
	bigZip, err := Archive(huge)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseBundle(bigZip); !errors.Is(err, ErrTooLarge) {
		t.Errorf("a zip that unpacks past the limit: %v", err)
	}
}

// The round trip: what the export writes is what an import reads back, scope by scope, with the same
// topic, key, text and writer, and nothing refused.
func TestExportThenImportGivesTheSameFacts(t *testing.T) {
	for name, exp := range complianceExports(t) {
		if name == mootstore.ScopePerson {
			continue // a person's own memory is imported through the door
		}
		files, err := Files(exp, true)
		if err != nil {
			t.Fatal(err)
		}
		archive, err := Archive(files)
		if err != nil {
			t.Fatal(err)
		}
		b, err := ParseBundle(archive)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if b.Manifest == nil || b.Manifest.ProtocolVersion != pinnedSpecVersion {
			t.Errorf("%s: manifest %+v", name, b.Manifest)
		}
		checkRoundTrip(t, name, exp, PlanImport(b, ImportOptions{Now: importNow}))
	}
}

func checkRoundTrip(t *testing.T, name string, exp Export, plan Plan) {
	t.Helper()
	if len(plan.Objects) != len(exp.Memories) {
		t.Fatalf("%s: %d objects planned for %d memories", name, len(plan.Objects), len(exp.Memories))
	}
	want := map[string]Memory{}
	for _, m := range exp.Memories {
		want[m.Extension.Topic+"/"+m.Extension.Key] = m
	}
	for _, p := range plan.Objects {
		if p.Fact == nil {
			t.Fatalf("%s: %s refused: %s", name, p.Identifier, p.Reason)
		}
		m, ok := want[p.Fact.ID]
		if !ok || p.Fact.Text != m.Body || p.Fact.Attributes[AttrImportedWriter] != learnedBy(m) {
			t.Errorf("%s: %+v does not match the exported %+v", name, p.Fact, m)
		}
		delete(want, p.Fact.ID)
	}
	if len(want) != 0 {
		t.Errorf("%s: not imported: %v", name, want)
	}
}

func learnedBy(m Memory) string {
	if len(m.Provenance) == 0 {
		return ""
	}
	return m.Provenance[0].ID
}
