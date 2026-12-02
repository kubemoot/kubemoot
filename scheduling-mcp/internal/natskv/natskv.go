// Package natskv is the crew's scheduled-records bucket as the scheduling handlers use it. The
// operator creates the bucket; this package only binds it, and a bucket that is not there yet is
// waited for with a doubling pause, never created.
package natskv

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/nats-io/nats.go"
)

// The wait for a bucket the operator has not created yet.
var (
	firstWait = 250 * time.Millisecond
	maxWait   = 2 * time.Second
	attempts  = 4
)

// KV implements handlers.KV over one NATS JetStream KV bucket.
type KV struct {
	js     nats.JetStreamContext
	name   string
	bucket nats.KeyValue // bound on first use
}

// New returns the store of the named bucket.
func New(js nats.JetStreamContext, bucket string) *KV { return &KV{js: js, name: bucket} }

func (k *KV) ensure() (nats.KeyValue, error) {
	if k.bucket != nil {
		return k.bucket, nil
	}
	wait := firstWait
	for attempt := 1; ; attempt++ {
		kv, err := k.js.KeyValue(k.name)
		if err == nil {
			k.bucket = kv
			return kv, nil
		}
		if !errors.Is(err, nats.ErrBucketNotFound) || attempt >= attempts {
			return nil, fmt.Errorf("open kv bucket %s: %w", k.name, err)
		}
		time.Sleep(wait)
		wait = min(wait*2, maxWait)
	}
}

// Put writes a record.
func (k *KV) Put(_ context.Context, key string, v []byte) error {
	kv, err := k.ensure()
	if err != nil {
		return err
	}
	_, err = kv.Put(key, v)
	return err
}

// Get reads a record; a record that is not there is nil, nil.
func (k *KV) Get(_ context.Context, key string) ([]byte, error) {
	kv, err := k.ensure()
	if err != nil {
		return nil, err
	}
	entry, err := kv.Get(key)
	if errors.Is(err, nats.ErrKeyNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return entry.Value(), nil
}

// Delete removes a record.
func (k *KV) Delete(_ context.Context, key string) error {
	kv, err := k.ensure()
	if err != nil {
		return err
	}
	return kv.Delete(key)
}

// Keys lists the keys. An empty bucket has none; any other failure is an error, never an empty list.
func (k *KV) Keys(_ context.Context) ([]string, error) {
	kv, err := k.ensure()
	if err != nil {
		return nil, err
	}
	lister, err := kv.ListKeys()
	if errors.Is(err, nats.ErrNoKeysFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list keys of %s: %w", k.name, err)
	}
	defer func() {
		if err := lister.Stop(); err != nil {
			log.Printf("stop key lister: %v", err)
		}
	}()
	var keys []string
	for key := range lister.Keys() {
		keys = append(keys, key)
	}
	return keys, nil
}
