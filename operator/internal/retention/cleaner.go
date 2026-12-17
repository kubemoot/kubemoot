/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package retention

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/kubemoot/kubemoot/operator/pkg/bus"
	"github.com/kubemoot/kubemoot/operator/pkg/crewscope"
)

// ConversationsBucket, DiscussStream, CoordinatorStream and RequestStream are the stores
// a crew's data lives in: each crew's own, in its namespace's account.
func ConversationsBucket(crew string) string { return bus.ConversationsBucket(crew) }

// DiscussStream is the crew's discussion stream.
func DiscussStream(crew string) string { return bus.DiscussStream(crew) }

// CoordinatorStream is the crew's coordinator decision log.
func CoordinatorStream(crew string) string { return bus.CoordinatorStream(crew) }

// RequestStream is the crew's request queue.
func RequestStream(crew string) string { return bus.RequestStream(crew) }

// KVEntry is one key of a bucket and when it was last written.
type KVEntry struct {
	Key     string
	Written time.Time
}

// Store is the part of NATS the cleanup uses.
type Store interface {
	// KVEntries lists the keys that begin with prefix, with the time each was last written.
	KVEntries(bucket, prefix string) ([]KVEntry, error)
	// DeleteKVKeys removes exact keys.
	DeleteKVKeys(bucket string, keys []string) error
	// PurgeStreamBefore removes the messages on a subject filter written before the time,
	// and returns how many it removed.
	PurgeStreamBefore(stream, subject string, before time.Time) (int, error)
}

// Removed counts what one run removed.
type Removed struct {
	Conversations int
	Other         int
	// EndedConversations are the conversations whose owner record was removed: no crew holds them any longer.
	EndedConversations []string
}

// Cleaner removes what a crew's policy says has expired.
type Cleaner struct {
	// Store is the store of the crew's namespace account; Stores picks it by namespace and wins when set.
	Store  Store
	Stores func(namespace string) Store
	// Crews names the crews of a namespace, whose conversation histories decide when an owner record
	// is orphaned. Nil counts the crew being cleaned only. An error skips the owner records of the run: a
	// record is never freed on a partial list.
	Crews func(namespace string) ([]string, error)
	Now   func() time.Time
}

// Run removes the crew's expired conversations and messages. Memory is not here: the Moot store expires
// its own facts. Each kind is tried
// even when another fails; every failure is returned together with what was removed.
// Only keys under the crew's own prefix and subjects are touched.
func (c *Cleaner) Run(scope crewscope.Scope, p Policy) (Removed, error) {
	if c.Stores != nil {
		scoped := *c
		scoped.Store = c.Stores(scope.Namespace)
		scoped.Stores = nil
		return scoped.Run(scope, p)
	}
	var out Removed
	var errs []error
	var err error
	now := c.Now()

	if p.Conversations > 0 {
		cutoff := now.Add(-p.Conversations)
		out.Conversations, err = c.expireKV(ConversationsBucket(scope.Crew), scope.ConversationPrefix(), cutoff)
		errs = appendErr(errs, err)
		// A conversation's owner record belongs to the namespace, not to a crew, so it is removed
		// only when no crew holds history of the conversation any longer: its removal is not counted
		// as a conversation, since it is the same one.
		out.EndedConversations, err = c.expireOrphanOwners(scope, cutoff)
		errs = appendErr(errs, err)
	}
	if p.Other > 0 {
		out.Other, err = c.expireStreams(scope, now.Add(-p.Other))
		errs = appendErr(errs, err)
	}
	return out, errors.Join(errs...)
}

func appendErr(errs []error, err error) []error {
	if err != nil {
		return append(errs, err)
	}
	return errs
}

// expireOrphanOwners deletes the owner records of the namespace last written before the cutoff
// whose conversation has no history left in any crew of the namespace. A conversation may involve
// several crews, each with its own window; the record outlives the first of them and goes with the
// last, so no crew's cleanup frees an id that another crew still holds history under.
func (c *Cleaner) expireOrphanOwners(scope crewscope.Scope, cutoff time.Time) ([]string, error) {
	namespace := scope.Namespace
	crews := []string{scope.Crew}
	if c.Crews != nil {
		others, err := c.Crews(namespace)
		if err != nil {
			return nil, fmt.Errorf("list the crews of %s: %w", namespace, err)
		}
		crews = append(crews, others...)
	}
	held := map[string]struct{}{}
	seen := map[string]struct{}{}
	for _, crew := range crews {
		if _, dup := seen[crew]; dup {
			continue
		}
		seen[crew] = struct{}{}
		bucket := ConversationsBucket(crew)
		histories, err := c.Store.KVEntries(bucket, bus.ConversationHistoryNamespacePrefix(namespace))
		if err != nil {
			return nil, fmt.Errorf("list %s: %w", bucket, err)
		}
		for _, h := range histories {
			if id := bus.ConversationIDOfHistoryKey(namespace, h.Key); id != "" {
				held[id] = struct{}{}
			}
		}
	}
	prefix := bus.ConversationOwnerPrefix(namespace)
	keys, err := c.expireKVWhere(bus.ConversationOwnersBucket, prefix, func(e KVEntry) bool {
		_, hasHistory := held[strings.TrimPrefix(e.Key, prefix)]
		return !hasHistory && e.Written.Before(cutoff)
	})
	ids := make([]string, len(keys))
	for n, k := range keys {
		ids[n] = strings.TrimPrefix(k, prefix)
	}
	return ids, err
}

// expireKV deletes every key under the prefix last written before the cutoff, and counts them.
func (c *Cleaner) expireKV(bucket, prefix string, cutoff time.Time) (int, error) {
	keys, err := c.expireKVWhere(bucket, prefix, func(e KVEntry) bool { return e.Written.Before(cutoff) })
	return len(keys), err
}

// expireKVWhere deletes the keys under the prefix whose entry the filter accepts, and returns them.
func (c *Cleaner) expireKVWhere(bucket, prefix string, accept func(KVEntry) bool) ([]string, error) {
	entries, err := c.Store.KVEntries(bucket, prefix)
	if err != nil {
		return nil, fmt.Errorf("list %s: %w", bucket, err)
	}
	var expired []string
	for _, e := range entries {
		if accept(e) {
			expired = append(expired, e.Key)
		}
	}
	if len(expired) == 0 {
		return nil, nil
	}
	if err := c.Store.DeleteKVKeys(bucket, expired); err != nil {
		return nil, fmt.Errorf("delete from %s: %w", bucket, err)
	}
	return expired, nil
}

// expireStreams removes the crew's messages written before the cutoff from each stream
// that carries them.
func (c *Cleaner) expireStreams(scope crewscope.Scope, cutoff time.Time) (int, error) {
	targets := []struct{ stream, subject string }{
		{DiscussStream(scope.Crew), scope.DiscussFilter()},
		{CoordinatorStream(scope.Crew), scope.CoordinatorFilter()},
		{RequestStream(scope.Crew), scope.RequestSubject()},
	}
	total := 0
	var errs []error
	for _, t := range targets {
		n, err := c.Store.PurgeStreamBefore(t.stream, t.subject, cutoff)
		if err != nil {
			errs = append(errs, fmt.Errorf("purge %s: %w", t.stream, err))
			continue
		}
		total += n
	}
	return total, errors.Join(errs...)
}
