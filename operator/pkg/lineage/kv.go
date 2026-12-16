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

// Of implements Store. A record that cannot be read is an error, so a limit is never decided on a
// partial list.
func (s KV) Of(ctx context.Context, conversation string) ([]Record, error) {
	keys, err := s.Bucket.ListKeysFiltered(ctx, ConversationPrefix(conversation)+">")
	if err != nil {
		return nil, err
	}
	var out []Record
	for key := range keys.Keys() {
		entry, err := s.Bucket.Get(ctx, key)
		if errors.Is(err, jetstream.ErrKeyNotFound) {
			continue
		}
		if err != nil {
			_ = keys.Stop()
			return nil, err
		}
		var r Record
		if err := json.Unmarshal(entry.Value(), &r); err != nil {
			_ = keys.Stop()
			return nil, fmt.Errorf("a lineage record of the conversation cannot be read: %w", err)
		}
		out = append(out, r)
	}
	return out, nil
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
