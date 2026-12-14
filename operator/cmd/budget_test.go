/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package main

import (
	"context"
	"testing"
	"time"

	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/manager"

	kubemootnats "github.com/kubemoot/kubemoot/operator/internal/nats"
)

// addRecorder is a manager that only records what is added to it.
type addRecorder struct {
	ctrl.Manager
	added []manager.Runnable
}

func (a *addRecorder) Add(r manager.Runnable) error {
	a.added = append(a.added, r)
	return nil
}

func TestMustAddBudgetWatcherAddsOneRunnableAndHandsBackABufferedChannel(t *testing.T) {
	t.Setenv("NATS_URL", "")
	mgr := &addRecorder{}

	events := mustAddBudgetWatcher(mgr, kubemootnats.BudgetKV{P: kubemootnats.NewPublisher("")})

	if len(mgr.added) != 1 {
		t.Fatalf("the manager holds %d runnables, want the one watcher", len(mgr.added))
	}
	if events == nil || cap(events) != budgetEventBuffer {
		t.Errorf("the events channel must be buffered by %d, got cap %d", budgetEventBuffer, cap(events))
	}
}

// With no NATS configured the watch has nothing to follow: the runnable retries and ends when the manager stops.
func TestTheBudgetWatcherEndsWhenTheManagerStopsAndSendsNoEvent(t *testing.T) {
	t.Setenv("NATS_URL", "")
	mgr := &addRecorder{}
	events := mustAddBudgetWatcher(mgr, kubemootnats.BudgetKV{P: kubemootnats.NewPublisher("")})
	runnable, ok := mgr.added[0].(manager.RunnableFunc)
	if !ok {
		t.Fatalf("the watcher is %T, want a RunnableFunc", mgr.added[0])
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- runnable(ctx) }()

	cancel()

	select {
	case err := <-done:
		if err != nil {
			t.Errorf("a stopped watcher returns no error, got %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the watcher did not stop with the manager")
	}
	select {
	case e := <-events:
		t.Errorf("no budget changed, yet an event came: %+v", e)
	default:
	}
}
