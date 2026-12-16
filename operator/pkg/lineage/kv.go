/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package lineage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/nats-io/nats.go/jetstream"
)

// KV is the Store over a NATS key-value bucket. The door opens the namespace's owner bucket, which
// it alone may write; a reader (the operator's export) opens the same bucket.
type KV struct {
	Bucket jetstream.KeyValue
}

// Put implements Store.
func (s KV) Put(ctx context.Context, r Record) error {
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	_, err = s.Bucket.Put(ctx, Key(r.Conversation, r.RequestID), data)
	return err
}

// Create implements Store: the write succeeds only when the key does not exist.
func (s KV) Create(ctx context.Context, r Record) error {
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	_, err = s.Bucket.Create(ctx, Key(r.Conversation, r.RequestID), data)
	if errors.Is(err, jetstream.ErrKeyExists) {
		return ErrExists
	}
	return err
}

// Of implements Store. A record that cannot be read is an error, so a limit is never decided on a
// partial list.
func (s KV) Of(ctx context.Context, conversation string) ([]Record, error) {
	return s.read(ctx, ConversationPrefix(conversation)+">")
}

// All implements Store.
func (s KV) All(ctx context.Context) ([]Record, error) {
	return s.read(ctx, KeyPrefix+">")
}

// read lists the records whose keys match filter.
func (s KV) read(ctx context.Context, filter string) ([]Record, error) {
	keys, err := s.Bucket.ListKeysFiltered(ctx, filter)
	if err != nil {
		return nil, err
	}
	var names []string
	for key := range keys.Keys() {
		names = append(names, key)
	}
	var out []Record
	for _, key := range names {
		r, found, err := s.get(ctx, key)
		if err != nil {
			return nil, err
		}
		if found {
			out = append(out, r)
		}
	}
	return out, nil
}

// get reads one record; found is false for a key that went away.
func (s KV) get(ctx context.Context, key string) (r Record, found bool, err error) {
	entry, err := s.Bucket.Get(ctx, key)
	if errors.Is(err, jetstream.ErrKeyNotFound) {
		return Record{}, false, nil
	}
	if err != nil {
		return Record{}, false, err
	}
	if err := json.Unmarshal(entry.Value(), &r); err != nil {
		return Record{}, false, fmt.Errorf("a lineage record cannot be read: %w", err)
	}
	return r, true, nil
}

// Erase implements Store.
func (s KV) Erase(ctx context.Context, conversation string) error {
	keys, err := s.Bucket.ListKeysFiltered(ctx, ConversationPrefix(conversation)+">")
	if err != nil {
		return err
	}
	var all []string
	for key := range keys.Keys() {
		all = append(all, key)
	}
	for _, key := range all {
		if err := s.Bucket.Purge(ctx, key); err != nil && !errors.Is(err, jetstream.ErrKeyNotFound) {
			return err
		}
	}
	return nil
}
