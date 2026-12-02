/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/kubemoot/kubemoot/operator/pkg/natsconn"
	"github.com/nats-io/nats.go"
)

// The wait for the crew's fitness artifacts bucket, which the operator creates: a bucket not there
// yet is waited for with a doubling pause, never created here. The runner holds no right to create one.
var (
	bucketFirstWait = 250 * time.Millisecond
	bucketMaxWait   = 4 * time.Second
	bucketAttempts  = 5
)

// maybeWriteTranscript writes the per-iteration transcript JSON to NATS Object
// Store when the operator wired the suite-iteration env (TRANSCRIPT_KEY +
// NATS_URL). It is best-effort: a failure logs and never fails the fitness run
// (the assertion result is the source of truth). Standalone CrewFitness tests (no
// suite context) have no TRANSCRIPT_KEY and are skipped.
func maybeWriteTranscript(outcome *RunOutcome, getenv func(string) string) {
	key := getenv("TRANSCRIPT_KEY")
	if key == "" {
		return // not a suite iteration - nothing to capture
	}
	natsURL := getenv("NATS_URL")
	if natsURL == "" {
		fmt.Fprintln(os.Stderr, "[fitness-runner] TRANSCRIPT_KEY set but NATS_URL empty — skipping transcript")
		return
	}
	bucket := getenv("TRANSCRIPT_BUCKET")
	if bucket == "" {
		fmt.Fprintln(os.Stderr, "[fitness-runner] TRANSCRIPT_KEY set but TRANSCRIPT_BUCKET empty, skipping transcript")
		return
	}

	blob, err := json.Marshal(outcome)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[fitness-runner] WARNING: marshal transcript: %v\n", err)
		return
	}
	if err := putObject(natsURL, bucket, key, blob); err != nil {
		fmt.Fprintf(os.Stderr, "[fitness-runner] WARNING: write transcript %s: %v\n", key, err)
		return
	}
	fmt.Printf("[fitness-runner] wrote transcript %s (%d events, %d bytes)\n",
		key, len(outcome.Events), len(blob))
}

// putObject connects to NATS, binds the crew's Object Store bucket, which the operator
// created, and writes the blob at key. Each call opens and drains its own connection: the
// runner is a short-lived Job that writes exactly one transcript.
func putObject(natsURL, bucket, key string, data []byte) error {
	nc, err := natsconn.ForURL(natsURL).Connect(nats.Name("fitness-runner-transcript"))
	if err != nil {
		return fmt.Errorf("connect NATS: %w", err)
	}
	defer nc.Close()

	js, err := nc.JetStream()
	if err != nil {
		return fmt.Errorf("jetstream: %w", err)
	}

	store, err := bindObjectStore(js, bucket)
	if err != nil {
		return err
	}

	if _, err := store.PutBytes(key, data); err != nil {
		return fmt.Errorf("put object %q: %w", key, err)
	}
	return nil
}

// bindObjectStore opens a bucket the operator created. A bucket that is not there yet is
// retried with a growing pause; any other error, a permission the Job lacks among them, ends it.
func bindObjectStore(js nats.JetStreamContext, bucket string) (nats.ObjectStore, error) {
	wait := bucketFirstWait
	for attempt := 1; ; attempt++ {
		store, err := js.ObjectStore(bucket)
		if err == nil {
			return store, nil
		}
		if !bucketMissing(err) || attempt >= bucketAttempts {
			return nil, fmt.Errorf("open object store %q: %w", bucket, err)
		}
		time.Sleep(wait)
		wait = min(wait*2, bucketMaxWait)
	}
}
