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
	"testing"
	"time"

	"github.com/nats-io/nats.go"

	"github.com/kubemoot/kubemoot/operator/pkg/bus"
)

const budgetKVNamespace = "team-a"

// A missing bucket, or no NATS at all, holds no limits and no use and refuses a limits write: an operator
// that started before the bootstrap job sees nothing and retries.
func TestBudgetKVWithNoBucketReadsNothingAndRefusesAWrite(t *testing.T) {
	p, _ := jetStreamPublisher(t)
	kv := BudgetKV{P: p}
	ctx := context.Background()
	if _, ok, err := kv.Limits(ctx, budgetKVNamespace); ok || err != nil {
		t.Errorf("limits ok=%v err=%v", ok, err)
	}
	if _, ok, err := kv.Used(ctx, budgetKVNamespace); ok || err != nil {
		t.Errorf("used ok=%v err=%v", ok, err)
	}
	if err := kv.PutLimits(ctx, budgetKVNamespace, bus.MootBudgetLimits{WindowMs: 1}); err == nil {
		t.Error("a write to a missing bucket succeeded")
	}
	if err := kv.DeleteLimits(ctx, budgetKVNamespace); err != nil {
		t.Errorf("deleting from a missing bucket: %v", err)
	}
	unset := BudgetKV{P: NewPublisher("")}
	if _, ok, err := unset.Limits(ctx, budgetKVNamespace); ok || err != nil {
		t.Errorf("unconfigured NATS: ok=%v err=%v", ok, err)
	}
}

func budgetBucket(t *testing.T) (BudgetKV, nats.KeyValue) {
	t.Helper()
	p, js := jetStreamPublisher(t)
	bucket, err := js.CreateKeyValue(&nats.KeyValueConfig{Bucket: bus.MootBudgetBucket, History: 1})
	if err != nil {
		t.Fatal(err)
	}
	return BudgetKV{P: p}, bucket
}

func TestBudgetKVWritesAndReadsLimits(t *testing.T) {
	kv, bucket := budgetBucket(t)
	ctx := context.Background()
	want := bus.MootBudgetLimits{WindowMs: 3_600_000, Tokens: 1000, AcceleratorMs: 60_000}
	if err := kv.PutLimits(ctx, budgetKVNamespace, want); err != nil {
		t.Fatal(err)
	}
	if got, ok, err := kv.Limits(ctx, budgetKVNamespace); err != nil || !ok || got != want {
		t.Errorf("limits = %+v ok=%v err=%v", got, ok, err)
	}
	if _, err := bucket.Get(budgetKVNamespace + ".limits"); err != nil {
		t.Errorf("the limits key is not <namespace>.limits: %v", err)
	}
	if _, ok, _ := kv.Used(ctx, budgetKVNamespace); ok {
		t.Error("a use appeared that nobody wrote")
	}
}

func TestBudgetKVReadsTheUseTheServiceWrote(t *testing.T) {
	kv, bucket := budgetBucket(t)
	// The placement service's record, written here as the service writes it.
	data, _ := json.Marshal(bus.MootBudgetUsed{WindowStart: 9, Tokens: 4, AcceleratorMs: 1500})
	if _, err := bucket.Put(bus.MootBudgetUsedKey(budgetKVNamespace), data); err != nil {
		t.Fatal(err)
	}
	if got, ok, err := kv.Used(context.Background(), budgetKVNamespace); err != nil || !ok || got.Tokens != 4 || got.AcceleratorMs != 1500 {
		t.Errorf("used = %+v ok=%v err=%v", got, ok, err)
	}
}

func TestBudgetKVDeletesBothKeysAndToleratesAMissingOne(t *testing.T) {
	kv, _ := budgetBucket(t)
	ctx := context.Background()
	if err := kv.PutLimits(ctx, budgetKVNamespace, bus.MootBudgetLimits{WindowMs: 1, Tokens: 1}); err != nil {
		t.Fatal(err)
	}
	if err := kv.DeleteLimits(ctx, budgetKVNamespace); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := kv.Limits(ctx, budgetKVNamespace); ok {
		t.Error("the limits key survived its deletion")
	}
	for i := 0; i < 2; i++ {
		if err := kv.DeleteUsed(ctx, budgetKVNamespace); err != nil {
			t.Errorf("delete %d of a use that may be missing: %v", i, err)
		}
	}
}

// An unreadable limits record is treated as none, so the next reconcile rewrites it.
func TestBudgetKVTreatsAnUnreadableLimitsRecordAsNone(t *testing.T) {
	p, js := jetStreamPublisher(t)
	bucket, err := js.CreateKeyValue(&nats.KeyValueConfig{Bucket: bus.MootBudgetBucket, History: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bucket.Put(bus.MootBudgetLimitsKey(budgetKVNamespace), []byte("not json")); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := (BudgetKV{P: p}).Limits(context.Background(), budgetKVNamespace); ok || err != nil {
		t.Errorf("ok=%v err=%v", ok, err)
	}
}

// The watch names the namespace of each use record the service writes, and ignores the operator's own keys.
func TestBudgetKVWatchNamesTheNamespaceOfEveryUseWritten(t *testing.T) {
	p, js := jetStreamPublisher(t)
	bucket, err := js.CreateKeyValue(&nats.KeyValueConfig{Bucket: bus.MootBudgetBucket, History: 1})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	seen := make(chan string, 8)
	done := make(chan error, 1)
	go func() { done <- BudgetKV{P: p}.WatchUsed(ctx, func(ns string) { seen <- ns }) }()
	// The watch starts after the keys held at its start: wait on its first delivery, not on time.
	if _, err := bucket.Put("team-b.limits", []byte("{}")); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 50; i++ {
		if _, err := bucket.Put(bus.MootBudgetUsedKey("team-b"), []byte("{}")); err != nil {
			t.Fatal(err)
		}
		select {
		case ns := <-seen:
			if ns != "team-b" {
				t.Fatalf("namespace = %q", ns)
			}
			cancel()
			if err := <-done; err == nil {
				t.Error("the watch returned no error at its end")
			}
			return
		case <-time.After(100 * time.Millisecond):
		}
	}
	t.Fatal("the watch never named the namespace of a written use")
}
