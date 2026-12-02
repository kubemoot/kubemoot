/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

// Package crewmemory reads a crew's working memory from the kubemoot_crew_memory
// NATS key-value bucket. It is public so tools outside the operator (the
// ompi-export command, kmctl) read facts through the one reader. It only reads.
package crewmemory

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/kubemoot/kubemoot/operator/pkg/crewscope"
)

// Bucket is the base name of the NATS KV bucket holding crew working memory. Each crew has its own,
// "<Bucket>_<crew>" (see BucketOf), so no permission over one crew's bucket reaches another's.
const Bucket = "kubemoot_crew_memory"

// BucketOf is the crew's own memory bucket.
func BucketOf(crew string) string { return Bucket + "_" + crew }

// Fact is one crew-memory entry as the agent runtime stores it: the key
// <ns>.<crew>.<topic>.<key> (crew scope) or <ns>.<crew>.u.<principalId>.<topic>.<key>
// (person scope) and the JSON value {value, learnedBy, learnedAt, usedAt}.
type Fact struct {
	Scope crewscope.Scope
	// Principal is the id of the person a person-scope fact is about, empty for a fact of
	// the crew. It is a keyed hash, never a name, subject or token.
	Principal string
	Topic     string
	Key       string
	Value     string
	LearnedBy string
	// LearnedInThread is the discussion thread the fact was learned in, empty for a
	// fact written before the runtime recorded it. It is what ties a fact to the
	// conversation that taught it.
	LearnedInThread string
	// LearnedAt and UsedAt are zero when the stored text is missing or not RFC 3339.
	LearnedAt time.Time
	UsedAt    time.Time
	// Revision and Recorded come from the key-value store, not from the stored
	// text: the revision number of the current value and when it was written.
	// They are zero when the reader does not know them.
	Revision uint64
	Recorded time.Time
}

// Entry is what the store returns for one key: the stored bytes and the
// store's own record of the revision. Value is empty when the key is gone.
type Entry struct {
	Value    []byte
	Revision uint64
	Created  time.Time
}

// Reader is the read-only subset of the NATS key-value store: list the keys
// and get one value.
type Reader interface {
	ListKVKeys(bucket string) ([]string, error)
	GetKVValue(bucket, key string) ([]byte, error)
}

// EntryReader is the read-only subset the export uses: list the keys and get
// one entry with the store's revision and time. It offers no way to write.
type EntryReader interface {
	ListKVKeys(bucket string) ([]string, error)
	GetKVEntry(bucket, key string) (Entry, error)
}

// storedFact is the JSON value the agent runtime writes.
type storedFact struct {
	Value     string `json:"value"`
	LearnedBy string `json:"learnedBy"`
	// LearnedInThread is optional: absent on facts written before it was recorded.
	LearnedInThread string `json:"learnedInThread"`
	LearnedAt       string `json:"learnedAt"`
	UsedAt          string `json:"usedAt"`
}

// Skipped names an entry that was read but could not be turned into a fact,
// and why. A skipped entry is reported, never dropped without a trace.
type Skipped struct {
	Key    string
	Reason string
}

// ReadResult is what ReadFacts found: the facts in order and the entries it skipped.
type ReadResult struct {
	Facts   []Fact
	Skipped []Skipped
}

// ErrOutOfScope reports a key that belongs to another crew or is not a memory key.
var ErrOutOfScope = errors.New("key is not in the crew's scope")

// ReadFacts returns every readable crew-scope fact of one crew, ordered by topic then
// key. Keys of other crews are ignored, and so are person-scope keys: a person's facts
// are personal data and are read only through ReadFactsOf or ReadEveryFact. An entry
// that does not parse is listed in Skipped and never fatal: one bad entry must not hide
// the rest. A store error is fatal, so an unreachable server is never mistaken for "no
// facts".
func ReadFacts(r EntryReader, scope crewscope.Scope) (ReadResult, error) {
	return readFacts(r, scope, func(person string) bool { return person == "" })
}

// ReadFactsOf returns the crew-scope facts of the crew and the person-scope facts of one
// person, and no other person's: a person's export holds their own facts and the crew's.
// An id that cannot be a key segment reads no person facts.
func ReadFactsOf(r EntryReader, scope crewscope.Scope, principalID string) (ReadResult, error) {
	valid := crewscope.ValidPersonID(principalID)
	return readFacts(r, scope, func(person string) bool {
		return person == "" || (valid && person == principalID)
	})
}

// ReadEveryFact returns the crew's facts and every person's. Only a caller that has
// already narrowed the result to one conversation or one person (LearnedInThreads) may
// pass it on.
func ReadEveryFact(r EntryReader, scope crewscope.Scope) (ReadResult, error) {
	return readFacts(r, scope, func(string) bool { return true })
}

// readFacts reads the facts of the crew whose person ("" for crew scope) the filter
// accepts. A key is judged by its name, before its value is read.
func readFacts(r EntryReader, scope crewscope.Scope, accept func(person string) bool) (ReadResult, error) {
	keys, err := r.ListKVKeys(BucketOf(scope.Crew))
	if err != nil {
		return ReadResult{}, fmt.Errorf("list %s keys: %w", BucketOf(scope.Crew), err)
	}
	var res ReadResult
	for _, key := range keys {
		if !strings.HasPrefix(key, scope.MemoryPrefix()) {
			continue
		}
		person, _ := scope.PersonOf(key)
		if !accept(person) {
			continue
		}
		entry, err := r.GetKVEntry(BucketOf(scope.Crew), key)
		if err != nil {
			return ReadResult{}, fmt.Errorf("read %s: %w", key, err)
		}
		f, perr := ParseFact(scope, key, entry)
		res.add(key, f, perr)
	}
	SortFacts(res.Facts)
	return res, nil
}

func (r *ReadResult) add(key string, f Fact, err error) {
	switch {
	case errors.Is(err, ErrOutOfScope):
	case err != nil:
		r.Skipped = append(r.Skipped, Skipped{Key: key, Reason: err.Error()})
	default:
		r.Facts = append(r.Facts, f)
	}
}

// StoreKey is the fact's key in the bucket: <namespace>.<crew>.<topic>.<key> for a crew
// fact, <namespace>.<crew>.u.<principalId>.<topic>.<key> for a person's.
func (f Fact) StoreKey() string {
	if f.Principal != "" {
		return f.Scope.PersonMemoryPrefix(f.Principal) + f.Topic + "." + f.Key
	}
	return f.Scope.Namespace + "." + f.Scope.Crew + "." + f.Topic + "." + f.Key
}

// SortFacts orders facts by topic, then key, then crew scope before a person's, then by
// person, so the order does not depend on how they were read.
func SortFacts(facts []Fact) {
	sort.Slice(facts, func(i, j int) bool {
		if facts[i].Topic != facts[j].Topic {
			return facts[i].Topic < facts[j].Topic
		}
		if facts[i].Key != facts[j].Key {
			return facts[i].Key < facts[j].Key
		}
		return facts[i].Principal < facts[j].Principal
	})
}

// ParseFact decodes one KV entry. It returns ErrOutOfScope for a key outside
// the scope, and another error for a missing value or a value that is not JSON.
func ParseFact(scope crewscope.Scope, key string, entry Entry) (Fact, error) {
	mk, err := crewscope.ParseMemoryKey(key)
	if err != nil || mk.Scope != scope {
		return Fact{}, ErrOutOfScope
	}
	person, topic, name, err := splitFactKey(scope, key, mk.Rest)
	if err != nil {
		return Fact{}, err
	}
	if len(entry.Value) == 0 {
		return Fact{}, errors.New("entry has no value")
	}
	var s storedFact
	if err := json.Unmarshal(entry.Value, &s); err != nil {
		return Fact{}, errors.New("value is not the expected JSON")
	}
	return Fact{
		Scope:           scope,
		Principal:       person,
		Topic:           topic,
		Key:             name,
		Value:           s.Value,
		LearnedBy:       s.LearnedBy,
		LearnedInThread: s.LearnedInThread,
		LearnedAt:       parseTime(s.LearnedAt),
		// usedAt defaults to learnedAt for entries written before touch-on-read.
		UsedAt:   parseTime(firstNonEmpty(s.UsedAt, s.LearnedAt)),
		Revision: entry.Revision,
		Recorded: entry.Created.UTC(),
	}, nil
}

// splitFactKey splits the part of a key after the crew into the person it is about ("" for a
// crew fact), the topic and the name. A person's key with an id that cannot be one is out of scope.
func splitFactKey(scope crewscope.Scope, key, rest string) (person, topic, name string, err error) {
	person, _ = scope.PersonOf(key)
	if person != "" {
		if !crewscope.ValidPersonID(person) {
			return "", "", "", ErrOutOfScope
		}
		rest = strings.TrimPrefix(rest, crewscope.PersonSegment+"."+person+".")
	}
	topic, name, ok := strings.Cut(rest, ".")
	if !ok || topic == "" || name == "" {
		return "", "", "", errors.New("key has no topic and name")
	}
	return person, topic, name, nil
}

func parseTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}
	}
	return t.UTC()
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// LearnedInThreads keeps the facts learned in one of threads. A fact with no
// recorded thread is never kept: nothing says which conversation taught it. The
// entries that could not be read are dropped too, as nothing says whose they were.
func LearnedInThreads(res ReadResult, threads map[string]struct{}) ReadResult {
	var out ReadResult
	for _, f := range res.Facts {
		if _, ok := threads[f.LearnedInThread]; ok && f.LearnedInThread != "" {
			out.Facts = append(out.Facts, f)
		}
	}
	return out
}
