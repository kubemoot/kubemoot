/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package controller

import (
	"errors"
	"fmt"

	"github.com/kubemoot/kubemoot/operator/pkg/crewmemory"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/retention"
	"github.com/kubemoot/kubemoot/operator/pkg/crewscope"
)

const (
	// conditionTypePersonMemory says whether the crew keeps facts about people: True while the
	// installer's opt-in is on, False once it is off and every person's facts are removed.
	conditionTypePersonMemory = "PersonMemory"
	reasonPersonMemoryOn      = "Enabled"
	reasonPersonMemoryOff     = "Disabled"
	reasonPersonMemoryFailed  = "ClearFailed"
)

// personMemoryStore is the part of the crew memory bucket the opt-in switch uses.
type personMemoryStore interface {
	ListKVKeys(bucket string) ([]string, error)
	CrewMemoryDelete(crew, key string) error
}

// reconcilePersonMemory removes every person's facts from the crew's memory once the
// installer's opt-in is off, and records the PersonMemory condition. Turning the opt-in off
// is the trigger: this reconcile deletes, key by key, and reads the bucket again to check
// that none is left, so a delete that failed is retried (it returns true) and is never
// reported as done. The daily retention sweep removes person facts that an agent not yet
// restarted wrote after this ran.
func (r *CrewReconciler) reconcilePersonMemory(crew *kubemootv1alpha1.Crew) (retry bool) {
	_, on, _ := retention.PersonMemory(crew)
	var prev metav1.Condition
	if c := meta.FindStatusCondition(crew.Status.Conditions, conditionTypePersonMemory); c != nil {
		prev = *c // a copy: setCrewCondition below rewrites the stored one
	}
	if on {
		setCrewCondition(crew, conditionTypePersonMemory, metav1.ConditionTrue, reasonPersonMemoryOn,
			"The crew keeps facts about people the installer opted in to.")
		return false
	}
	if prev.Status == metav1.ConditionFalse && prev.Reason == reasonPersonMemoryOff {
		return false
	}
	store := r.personMemoryStore(crew.Namespace)
	if store == nil {
		return false
	}
	n, err := erasePersonMemory(store, scopeOf(crew))
	if err != nil {
		logf.Log.Error(err, "Could not remove the facts about people from crew memory", "crew", crew.Name)
		setCrewCondition(crew, conditionTypePersonMemory, metav1.ConditionFalse, reasonPersonMemoryFailed,
			"Person memory is off; removing the facts kept about people failed and is retried.")
		if prev.Reason != reasonPersonMemoryFailed {
			r.warn(crew, "PersonMemory"+reasonPersonMemoryFailed, "Removing the facts kept about people failed; it is retried.")
		}
		return true
	}
	if n > 0 {
		logf.Log.Info("Removed the facts about people from crew memory", "crew", crew.Name, "facts", n)
	}
	setCrewCondition(crew, conditionTypePersonMemory, metav1.ConditionFalse, reasonPersonMemoryOff,
		"The crew keeps no facts about people.")
	return false
}

func (r *CrewReconciler) warn(crew *kubemootv1alpha1.Crew, reason, message string) {
	if r.Recorder != nil {
		r.Recorder.Eventf(crew, nil, corev1.EventTypeWarning, reason, "Reconcile", "%s", message)
	}
}

// personMemoryStore is the bucket the switch deletes from: the test's, else the NATS
// publisher; nil when neither is configured.
func (r *CrewReconciler) personMemoryStore(namespace string) personMemoryStore {
	if r.personStore != nil {
		return r.personStore
	}
	if r.NATS.Configured() {
		return r.NATS.In(namespace)
	}
	return nil
}

// erasePersonMemory deletes every person-scope key of the crew, by key shape (a crew fact
// whose topic is "u" is not one), and returns how many it deleted. It then lists the bucket
// again and fails if any remains.
func erasePersonMemory(store personMemoryStore, scope crewscope.Scope) (int, error) {
	keys, err := store.ListKVKeys(crewmemory.BucketOf(scope.Crew))
	if err != nil {
		return 0, fmt.Errorf("list crew memory: %w", err)
	}
	deleted := 0
	var errs []error
	for _, k := range keys {
		if !scope.IsPersonMemoryKey(k) {
			continue
		}
		if err := store.CrewMemoryDelete(scope.Crew, k); err != nil {
			errs = append(errs, err)
			continue
		}
		deleted++
	}
	if len(errs) > 0 {
		return deleted, errors.Join(errs...)
	}
	return deleted, nil
}
