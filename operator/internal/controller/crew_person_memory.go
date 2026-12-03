/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package controller

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/retention"
)

const (
	// conditionTypePersonMemory says whether the crew's agents are told to keep facts about people:
	// True while the installer's opt-in is on. Whether the Moot's store accepts them is the store's own
	// setting (people), and what it keeps is the store's rule.
	conditionTypePersonMemory = "PersonMemory"
	reasonPersonMemoryOn      = "Enabled"
	reasonPersonMemoryOff     = "Disabled"
)

// reconcilePersonMemory records the PersonMemory condition. It deletes nothing: person facts live in
// the Moot store, which refuses them unless its people switch is on and removes them by erasure and
// by its retention.
func (r *CrewReconciler) reconcilePersonMemory(crew *kubemootv1alpha1.Crew) {
	if _, on, _ := retention.PersonMemory(crew); on {
		setCrewCondition(crew, conditionTypePersonMemory, metav1.ConditionTrue, reasonPersonMemoryOn,
			"The crew's agents are told to keep facts about people the installer opted in to.")
		return
	}
	setCrewCondition(crew, conditionTypePersonMemory, metav1.ConditionFalse, reasonPersonMemoryOff,
		"The crew's agents are told to keep no facts about people.")
}

// note records a Normal event: something expected, such as a skipped step, that is worth saying.
func (r *CrewReconciler) note(crew *kubemootv1alpha1.Crew, reason, message string) {
	if r.Recorder != nil {
		r.Recorder.Eventf(crew, nil, "Normal", reason, "Reconcile", "%s", message)
	}
}

func (r *CrewReconciler) warn(crew *kubemootv1alpha1.Crew, reason, message string) {
	if r.Recorder != nil {
		r.Recorder.Eventf(crew, nil, "Warning", reason, "Reconcile", "%s", message)
	}
}
