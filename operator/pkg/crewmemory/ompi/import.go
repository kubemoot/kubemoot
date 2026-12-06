/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package ompi

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/kubemoot/kubemoot/operator/pkg/crewmemory"
	"github.com/kubemoot/kubemoot/operator/pkg/secretscreen"
)

// Import reads an OMPI export (the zip or the JSON the export produces) and plans what it would write
// into one scope. It follows the same working spec as the export (see SpecVersion) and the spec's
// rules for a receiver: a memory object is checked against its required fields (section 1.3), a
// forgotten identifier is never restored (section 3.3.6), imported provenance is the origin's claim and
// is kept only as pseudonymous ids (section 3.5.7), credentials are not memory (section 3.5.6) and
// every object gets a receipt with a reason when it is not taken (section 3.5.4).

// Limits of one import. A scope holds at most 5000 facts, so a larger import could not be kept.
const (
	// MaxObjects is the most memory objects one import carries.
	MaxObjects = 5000
	// MaxUnpacked bounds what a zip may unpack to, whatever its headers claim.
	MaxUnpacked = 32 << 20
	// MaxFactText is the longest text the Moot store keeps in a fact.
	MaxFactText = 8 << 10

	maxReasonLen = 200
	// maxIdentifierLen bounds an identifier: it is echoed in the receipt and may become a label.
	maxIdentifierLen     = 256
	contributorHuman     = "human"
	contributionAuthored = "authored"
	zipMagic             = "PK\x03\x04"
	// Names the importer gives a fact that the origin did not name by a topic and a key.
	foreignTopic = "imported"
	// AttrImported labels a fact that came from an import: its provenance is the origin's claim.
	AttrImported = "imported"
	// AttrOMPIIdentifier keeps the origin's identifier on a fact whose key was derived from it.
	AttrOMPIIdentifier = "ompiIdentifier"
	// AttrImportedWriter keeps the origin's claim of who wrote an imported fact, as a pseudonymous id.
	AttrImportedWriter = "importedWriter"
	// AttrLearnedBy is the attribute the runtime and the operator use for the writer.
	AttrLearnedBy = "learnedBy"
	// HumanPseudonymPrefix starts the pseudonymous id of a person named in an imported provenance.
	HumanPseudonymPrefix = "person-"
)

// Statuses of one imported object, as the receipt names them.
const (
	StatusAccepted = "accepted"
	StatusMerged   = "merged"
	StatusReplaced = "replaced"
	StatusRefused  = "refused"
)

// ErrUnsupportedVersion is returned for an export of a protocol version this importer does not read.
var ErrUnsupportedVersion = errors.New("unsupported protocol_version")

// ErrTooLarge is returned for an import larger than the limits above.
var ErrTooLarge = errors.New("the import is larger than one scope can keep")

// importableVersions are the protocol versions an import reads: the one the export writes, and the one
// the spec's own manifest example still carries.
var importableVersions = []string{SpecVersion, "0.5"}

// factName is a topic or a key as the operator's memory routes accept it.
var factName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

var unsafeID = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// Bundle is an import as read: the manifest when there is one, and the raw memory objects.
type Bundle struct {
	Manifest *Manifest
	objects  []rawObject
}

// Objects is how many objects (memories and tombstones) the bundle holds.
func (b Bundle) Objects() int { return len(b.objects) }

type rawObject struct {
	name string
	data []byte
}

// ParseBundle reads an import: a zip as the export writes it (manifest.json and memories/*.json, any
// markdown projection ignored), or JSON: {"manifest": {...}, "memories": [...]}, an array of memory
// objects, one memory object, or a manifest alone. It does not check the objects, which PlanImport
// reports one by one. An unreadable bundle, a manifest that does not conform and a protocol version
// this importer does not read fail the whole import.
func ParseBundle(data []byte) (Bundle, error) {
	if bytes.HasPrefix(data, []byte(zipMagic)) {
		return parseZip(data)
	}
	return parseJSON(data)
}

func parseZip(data []byte) (Bundle, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return Bundle{}, fmt.Errorf("not a readable zip: %w", err)
	}
	b, manifest, err := unpack(zr)
	if err != nil {
		return Bundle{}, err
	}
	if manifest == nil {
		return Bundle{}, errors.New("not an OMPI export: the zip has no " + ManifestFile)
	}
	if b.Manifest, err = readManifest(manifest); err != nil {
		return Bundle{}, err
	}
	return b, nil
}

// unpack reads the manifest and the memory files of a zip; the markdown projection and anything else is ignored.
func unpack(zr *zip.Reader) (b Bundle, manifest []byte, err error) {
	budget := int64(MaxUnpacked)
	sort.Slice(zr.File, func(i, j int) bool { return zr.File[i].Name < zr.File[j].Name })
	for _, f := range zr.File {
		name := path.Clean(f.Name)
		isManifest, isMemory := name == ManifestFile, isMemoryFile(name)
		if !isManifest && !isMemory {
			continue
		}
		if isMemory && len(b.objects) >= MaxObjects {
			return Bundle{}, nil, ErrTooLarge
		}
		content, err := readCapped(f, &budget)
		if err != nil {
			return Bundle{}, nil, err
		}
		if isManifest {
			manifest = content
		} else {
			b.objects = append(b.objects, rawObject{name: name, data: content})
		}
	}
	return b, manifest, nil
}

func isMemoryFile(name string) bool {
	return path.Dir(name) == MemoriesDir && strings.HasSuffix(name, ".json")
}

// readCapped reads one zip entry, however large its header says it is, within what is left of the budget.
func readCapped(f *zip.File, budget *int64) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, fmt.Errorf("zip entry %s: %w", f.Name, err)
	}
	defer func() { _ = rc.Close() }()
	content, err := io.ReadAll(io.LimitReader(rc, *budget+1))
	if err != nil {
		return nil, fmt.Errorf("zip entry %s: %w", f.Name, err)
	}
	*budget -= int64(len(content))
	if *budget < 0 {
		return nil, ErrTooLarge
	}
	return content, nil
}

func parseJSON(data []byte) (Bundle, error) {
	var top any
	if err := json.Unmarshal(data, &top); err != nil {
		return Bundle{}, errors.New("not an OMPI export: it is neither a zip nor JSON")
	}
	switch v := top.(type) {
	case []any:
		return bundleOf(nil, v)
	case map[string]any:
		return parseJSONObject(v)
	}
	return Bundle{}, errors.New("not an OMPI export: expected a JSON object or array")
}

func parseJSONObject(v map[string]any) (Bundle, error) {
	if mem, ok := v["memories"]; ok {
		list, isList := mem.([]any)
		if !isList {
			return Bundle{}, errors.New(`not an OMPI export: "memories" is not an array`)
		}
		var manifest []byte
		if m, has := v["manifest"]; has {
			manifest, _ = json.Marshal(m)
		}
		return bundleOf(manifest, list)
	}
	if _, ok := v["identifier"]; ok {
		return bundleOf(nil, []any{v})
	}
	if _, ok := v["origin"]; ok { // a manifest alone: nothing to import
		raw, _ := json.Marshal(v)
		m, err := readManifest(raw)
		return Bundle{Manifest: m}, err
	}
	return Bundle{}, errors.New("not an OMPI export: no manifest, no memories and no identifier")
}

func bundleOf(manifest []byte, list []any) (Bundle, error) {
	if len(list) > MaxObjects {
		return Bundle{}, ErrTooLarge
	}
	var b Bundle
	if manifest != nil {
		m, err := readManifest(manifest)
		if err != nil {
			return Bundle{}, err
		}
		b.Manifest = m
	}
	for i, item := range list {
		raw, _ := json.Marshal(item)
		b.objects = append(b.objects, rawObject{name: fmt.Sprintf("memories[%d]", i), data: raw})
	}
	return b, nil
}

func readManifest(raw []byte) (*Manifest, error) {
	if err := ValidateManifest(raw); err != nil {
		return nil, fmt.Errorf("the manifest does not conform: %s", brief(err.Error()))
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("the manifest does not conform: %s", brief(err.Error()))
	}
	for _, v := range importableVersions {
		if m.ProtocolVersion == v {
			return &m, nil
		}
	}
	return nil, fmt.Errorf("%w %q: this importer reads %s",
		ErrUnsupportedVersion, brief(m.ProtocolVersion), strings.Join(importableVersions, " and "))
}

// ImportOptions are what the receiving Moot decides.
type ImportOptions struct {
	// PeopleKept is true when the Moot keeps data about people. When it does not, an object that names a
	// person as a contributor is refused, as the store refuses a fact that names a person as its source.
	PeopleKept bool
	// Now is the time an object's valid_until is judged against.
	Now time.Time
}

// PlannedFact is a fact an import would write: the id the memory routes use ("topic/key"), the text and
// the labels.
type PlannedFact struct {
	ID         string
	Text       string
	Attributes map[string]string
}

// Planned is the importer's decision on one object: a fact to write, or a refusal with its reason. The
// reason never holds the object's text.
type Planned struct {
	Identifier string
	Fact       *PlannedFact
	Reason     string
}

// Plan is the importer's decision on a whole bundle.
type Plan struct {
	Objects []Planned
	// Tombstones counts the forget records the bundle carried; they are honored, never imported.
	Tombstones int
}

// memoryDoc is the part of a memory object the importer reads.
type memoryDoc struct {
	// name is where the object came from in the import (a file or an index), the stand-in for an
	// identifier that cannot be shown.
	name       string
	Identifier string        `json:"identifier"`
	MediaType  string        `json:"media_type"`
	Body       string        `json:"body"`
	Scope      []string      `json:"scope"`
	ValidUntil string        `json:"valid_until"`
	Stub       bool          `json:"stub"`
	Forgotten  string        `json:"forgotten_at"`
	Provenance []Contributor `json:"provenance"`
	Extension  struct {
		Topic string `json:"topic"`
		Key   string `json:"key"`
	} `json:"x-kubemoot"`
}

// PlanImport decides, for every object of the bundle, the fact it becomes or why it is refused. It
// reads no store and changes nothing. Tombstones (a stub object with forgotten_at) are collected first,
// so an identifier forgotten anywhere in the bundle is not restored wherever it appears.
func PlanImport(b Bundle, opts ImportOptions) Plan {
	var plan Plan
	forgotten := map[string]bool{}
	var docs []memoryDoc
	for _, o := range b.objects {
		doc, tombstone, reason := readObject(o)
		doc.name = o.name
		switch {
		case reason != "":
			plan.Objects = append(plan.Objects, Planned{Identifier: identifierOf(o), Reason: reason})
		case tombstone:
			forgotten[doc.Identifier] = true
			plan.Tombstones++
		default:
			docs = append(docs, doc)
		}
	}
	seen, ids := map[string]bool{}, map[string]string{}
	for _, doc := range docs {
		plan.Objects = append(plan.Objects, planMemory(doc, forgotten, seen, ids, opts))
	}
	return plan
}

// identifierOf is the identifier of an object that could not be read, for its receipt line; empty when
// it has none.
func identifierOf(o rawObject) string {
	var probe struct {
		Identifier string `json:"identifier"`
	}
	bad := json.Unmarshal(o.data, &probe) != nil || len(probe.Identifier) > 128
	if bad || secretscreen.Redact(probe.Identifier) != probe.Identifier {
		return o.name
	}
	return probe.Identifier
}

// readObject parses one object. A stub with forgotten_at is a tombstone. Anything else must conform to the
// memory schema, which holds the spec's required fields.
func readObject(o rawObject) (doc memoryDoc, tombstone bool, reason string) {
	if err := json.Unmarshal(o.data, &doc); err != nil {
		return doc, false, "invalid: not a memory object"
	}
	if doc.Stub && doc.Forgotten != "" {
		if doc.Identifier == "" {
			return doc, false, "invalid: a tombstone needs an identifier"
		}
		if _, err := time.Parse(time.RFC3339, doc.Forgotten); err != nil {
			return doc, false, "invalid: forgotten_at is not a date-time"
		}
		return doc, true, ""
	}
	if err := ValidateMemory(o.data); err != nil {
		return doc, false, "invalid: " + brief(err.Error())
	}
	return doc, false, ""
}

func planMemory(doc memoryDoc, forgotten, seen map[string]bool, ids map[string]string, opts ImportOptions) Planned {
	shown := showable(doc)
	refuse := func(reason string) Planned { return Planned{Identifier: shown, Reason: reason} }
	if len(doc.Identifier) > maxIdentifierLen {
		return refuse(fmt.Sprintf("invalid: the identifier is longer than %d characters", maxIdentifierLen))
	}
	if seen[doc.Identifier] {
		return refuse("duplicate: the identifier appears twice in this import")
	}
	seen[doc.Identifier] = true
	if forgotten[doc.Identifier] {
		return refuse("forgotten: a tombstone in this import says it was forgotten, and a forgotten memory is not restored")
	}
	if reason := refusedByRule(doc, opts); reason != "" {
		return refuse(reason)
	}
	topic, key, derived := nameOf(doc)
	if reason := refusedAsCredential(doc.Body, topic, key); reason != "" {
		return refuse(reason)
	}
	id := topic + "/" + key
	if ids[id] != "" {
		return refuse("duplicate: another object of this import has the same topic and key")
	}
	ids[id] = doc.Identifier
	// The writer is the administrator who imports, as for an edit (an import is never taken for an
	// agent's own memory); the origin's claim of who wrote it is kept apart, as a pseudonymous id.
	attrs := map[string]string{"topic": topic, "key": key, AttrImported: "ompi"}
	crewmemory.MarkHumanWrite(attrs)
	if writer := writerOf(doc.Provenance); writer != "" {
		attrs[AttrImportedWriter] = writer
	}
	if derived && shown == doc.Identifier {
		attrs[AttrOMPIIdentifier] = doc.Identifier
	}
	fact := &PlannedFact{ID: id, Text: strings.TrimSpace(doc.Body), Attributes: attrs}
	return Planned{Identifier: shown, Fact: fact}
}

// showable is the identifier as a receipt may show it and a label may carry it: the identifier itself when
// it is short and holds no credential, else where the object came from, so a credential in an identifier
// is never echoed.
func showable(doc memoryDoc) string {
	if len(doc.Identifier) > maxIdentifierLen || secretscreen.Redact(doc.Identifier) != doc.Identifier {
		return doc.name
	}
	return doc.Identifier
}

// refusedAsCredential is the reason a text, topic or key holds a credential, which is not memory (section
// 3.5.6); empty when none does. The reason names a shape, never the text.
func refusedAsCredential(body, topic, key string) string {
	if shape, found := secretscreen.Find(body); found {
		return "credential: the text holds a credential (" + shape + "), which is not memory"
	}
	if secretscreen.Redact(topic) != topic || secretscreen.Redact(key) != key {
		return "credential: its topic or key holds a credential, which is not memory"
	}
	return ""
}

// refusedByRule is the reason the Moot's data rule, or the kind of memory it keeps, refuses an object; empty
// when it does not.
func refusedByRule(doc memoryDoc, opts ImportOptions) string {
	if reason := refusedByShape(doc); reason != "" {
		return reason
	}
	if expired(doc.ValidUntil, opts.Now) {
		return "expired: valid_until has passed"
	}
	if !opts.PeopleKept && namesAPerson(doc.Provenance) {
		return "people: its provenance names a person, and this Moot keeps nothing about people"
	}
	return ""
}

// refusedByShape refuses what the Moot's memory cannot hold: a body that is not text, a person's own memory,
// no text, or more text than the store keeps in a fact.
func refusedByShape(doc memoryDoc) string {
	if !strings.HasPrefix(doc.MediaType, "text/") {
		return "media_type: only text is kept, not " + brief(doc.MediaType)
	}
	for _, s := range doc.Scope {
		if strings.HasPrefix(s, "person:") {
			return "scope: a person's memory is imported through the door, by that person, not here"
		}
	}
	if strings.TrimSpace(doc.Body) == "" {
		return "body: no text"
	}
	if len(doc.Body) > MaxFactText {
		return fmt.Sprintf("body: more than %d KiB, which the store does not keep in one fact", MaxFactText>>10)
	}
	return ""
}

// namesAPerson is true when a contributor is a human other than the administrator role.
func namesAPerson(p []Contributor) bool {
	for _, c := range p {
		if c.Kind == contributorHuman && c.ID != administrator {
			return true
		}
	}
	return false
}

// nameOf is the topic and key a memory is kept under: Kubemoot's own when the object carries them (an
// export of Kubemoot's), else a topic of "imported" and the identifier as the key (derived is true).
func nameOf(doc memoryDoc) (topic, key string, derived bool) {
	if factName.MatchString(doc.Extension.Topic) && factName.MatchString(doc.Extension.Key) {
		return doc.Extension.Topic, doc.Extension.Key, false
	}
	if factName.MatchString(doc.Identifier) {
		return foreignTopic, doc.Identifier, true
	}
	sum := sha256.Sum256([]byte(doc.Identifier))
	return foreignTopic, "ompi-" + hex.EncodeToString(sum[:])[:32], true
}

// writerOf names who the origin says wrote the memory by a pseudonymous id: an agent or a system by its id,
// the administrator role as it is, and a person only as a hash of their id, never their name. The origin's
// provenance is its claim, so this is a label, not a fact about who wrote it here (section 3.5.7).
func writerOf(p []Contributor) string {
	if len(p) == 0 {
		return ""
	}
	pick := p[0]
	for _, c := range p {
		if c.Contribution == contributionAuthored {
			pick = c
			break
		}
	}
	if pick.Kind == contributorHuman && pick.ID != administrator {
		sum := sha256.Sum256([]byte(pick.ID))
		return HumanPseudonymPrefix + hex.EncodeToString(sum[:])[:12]
	}
	id := strings.Trim(unsafeID.ReplaceAllString(pick.ID, "-"), "-.")
	if len(id) > 64 {
		id = id[:64]
	}
	return id
}

// Brief shortens a reason to one safe line: redacted, one line, bounded at a character boundary. A receipt
// line and a store's reason both go through it, so neither can carry a credential or a long text.
func Brief(s string) string {
	s = strings.Join(strings.Fields(secretscreen.Redact(s)), " ")
	if len(s) <= maxReasonLen {
		return s
	}
	cut := maxReasonLen
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "..."
}

// brief is Brief, for the reasons this file builds.
func brief(s string) string { return Brief(s) }

// expired is true when a valid_until is a time at or before now.
func expired(validUntil string, now time.Time) bool {
	until, err := time.Parse(time.RFC3339, validUntil)
	return err == nil && !now.IsZero() && !until.After(now)
}
