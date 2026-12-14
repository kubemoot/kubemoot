/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package nats

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/nats-io/nats.go"

	"github.com/kubemoot/kubemoot/operator/pkg/bus"
)

// BudgetKV is the operator's side of the Moot budget bucket, over the publisher of the cluster
// account. The operator writes the limits key of a Moot and reads its used key; the placement service
// writes the used key. The bucket is opened on each use, so a bucket the cluster bootstrap has not
// made yet, or a NATS that cannot be reached, is an error for that call and never a remembered state.
type BudgetKV struct{ P *Publisher }

// errBudgetBucketMissing says the bucket is not there yet or NATS is not configured: there is nothing to
// read, which is not a failure of a read.
var errBudgetBucketMissing = fmt.Errorf("the %s bucket does not exist yet", bus.MootBudgetBucket)

func (b BudgetKV) open() (nats.KeyValue, error) {
	if b.P.url == "" {
		return nil, errBudgetBucketMissing
	}
	kv, err := b.P.keyValue(bus.MootBudgetBucket)
	if err != nil {
		return nil, err
	}
	if kv == nil {
		return nil, errBudgetBucketMissing
	}
	return kv, nil
}

// PutLimits writes the limits of the Moot that owns the namespace.
func (b BudgetKV) PutLimits(_ context.Context, namespace string, l bus.MootBudgetLimits) error {
	kv, err := b.open()
	if err != nil {
		return err
	}
	data, err := json.Marshal(l)
	if err != nil {
		return err
	}
	_, err = kv.Put(bus.MootBudgetLimitsKey(namespace), data)
	return err
}

// Limits reads the limits key, and false when the Moot has none.
func (b BudgetKV) Limits(_ context.Context, namespace string) (bus.MootBudgetLimits, bool, error) {
	kv, err := b.open()
	if errors.Is(err, errBudgetBucketMissing) {
		return bus.MootBudgetLimits{}, false, nil
	}
	if err != nil {
		return bus.MootBudgetLimits{}, false, err
	}
	entry, err := kv.Get(bus.MootBudgetLimitsKey(namespace))
	if errors.Is(err, nats.ErrKeyNotFound) {
		return bus.MootBudgetLimits{}, false, nil
	}
	if err != nil {
		return bus.MootBudgetLimits{}, false, err
	}
	var l bus.MootBudgetLimits
	if err := json.Unmarshal(entry.Value(), &l); err != nil {
		return bus.MootBudgetLimits{}, false, nil // an unreadable record is rewritten
	}
	return l, true, nil
}

// DeleteLimits removes the limits key: the Moot has no budget, so nothing is limited. A missing key or bucket
// is not an error.
func (b BudgetKV) DeleteLimits(_ context.Context, namespace string) error {
	return b.delete(bus.MootBudgetLimitsKey(namespace))
}

// DeleteUsed removes the used key. It is the cleanup of a deleted Moot and nothing else: the operator never
// writes a use figure.
func (b BudgetKV) DeleteUsed(_ context.Context, namespace string) error {
	return b.delete(bus.MootBudgetUsedKey(namespace))
}

func (b BudgetKV) delete(key string) error {
	kv, err := b.open()
	if errors.Is(err, errBudgetBucketMissing) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := kv.Delete(key); err != nil && !errors.Is(err, nats.ErrKeyNotFound) {
		return err
	}
	return nil
}

// Used reads the use of the namespace's Moot in the current window, and false when the meter has counted
// nothing yet.
func (b BudgetKV) Used(_ context.Context, namespace string) (bus.MootBudgetUsed, bool, error) {
	kv, err := b.open()
	if errors.Is(err, errBudgetBucketMissing) {
		return bus.MootBudgetUsed{}, false, nil
	}
	if err != nil {
		return bus.MootBudgetUsed{}, false, err
	}
	entry, err := kv.Get(bus.MootBudgetUsedKey(namespace))
	if errors.Is(err, nats.ErrKeyNotFound) {
		return bus.MootBudgetUsed{}, false, nil
	}
	if err != nil {
		return bus.MootBudgetUsed{}, false, err
	}
	var used bus.MootBudgetUsed
	if err := json.Unmarshal(entry.Value(), &used); err != nil {
		return bus.MootBudgetUsed{}, false, fmt.Errorf("the used record of %s: %w", namespace, err)
	}
	return used, true, nil
}

// WatchUsed calls changed with the namespace of every used key the meter writes, until ctx ends or the watch
// breaks (the returned error). It reacts to the bucket; nothing is polled.
func (b BudgetKV) WatchUsed(ctx context.Context, changed func(namespace string)) error {
	kv, err := b.open()
	if err != nil {
		return err
	}
	w, err := kv.Watch("*."+bus.MootBudgetUsedSuffix, nats.MetaOnly(), nats.IgnoreDeletes())
	if err != nil {
		return fmt.Errorf("watch %s: %w", bus.MootBudgetBucket, err)
	}
	defer func() { _ = w.Stop() }()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case e, ok := <-w.Updates():
			if !ok {
				return errors.New("the budget watch closed")
			}
			if e == nil {
				continue // the keys held at the start have all arrived
			}
			if ns, isBudget := bus.MootBudgetNamespace(e.Key()); isBudget {
				changed(ns)
			}
		}
	}
}
