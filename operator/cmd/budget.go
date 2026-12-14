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
	"os"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/manager"

	kubemootnats "github.com/kubemoot/kubemoot/operator/internal/nats"
)

// budgetEventBuffer is how many namespaces' use changes wait for the Moot controller.
const budgetEventBuffer = 64

// mustAddBudgetWatcher runs the watch on the Moot budget bucket: each use record the placement service
// writes wakes the Moot of its namespace, so status.budget follows the meter and nothing polls. The watch
// starts when the bucket exists and starts again if it breaks.
func mustAddBudgetWatcher(mgr ctrl.Manager, kv kubemootnats.BudgetKV) <-chan event.GenericEvent {
	events := make(chan event.GenericEvent, budgetEventBuffer)
	watcher := manager.RunnableFunc(func(ctx context.Context) error {
		return runWithRetry(ctx, "moot budget", func(ctx context.Context) error {
			return kv.WatchUsed(ctx, func(namespace string) {
				// The event names the namespace; the Moot controller maps it to the Moot that owns it.
				select {
				case events <- event.GenericEvent{Object: &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: namespace}}}:
				case <-ctx.Done():
				}
			})
		})
	})
	if err := mgr.Add(watcher); err != nil {
		setupLog.Error(err, registerFailMsg, "runnable", "moot budget watcher")
		os.Exit(1)
	}
	return events
}
