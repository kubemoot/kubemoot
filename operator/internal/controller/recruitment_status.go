/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package controller

import (
	"fmt"
	"time"

	"github.com/google/uuid"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	kubemootnats "github.com/kubemoot/kubemoot/operator/internal/nats"
	"github.com/kubemoot/kubemoot/operator/pkg/mesh"
)

const (
	// recruitStatusType is the messageType of the operator's status message the coordinator reads.
	recruitStatusType = "recruit_status"
	// recruitStatusSignal is the signal token of the status subject: kubemoot.lifecycle.<ns>.<crew>.recruit.operator.
	recruitStatusSignal = "recruit"
	recruitStatusSender = "operator"
	// The keys of the status message.
	statusKeyThread   = "threadId"
	statusKeyMetadata = "metadata"
	statusKeyAgents   = "agents"
)

// publishStatus tells the requesting crew's coordinator where the request stands, on the crew's lifecycle subject
// (the one the coordinator already listens on), so it learns that a seat is Ready, or that the request ended, from a
// state and not from a wait. The message holds ids, the phase and the reason, never the question or the person.
// A failed publish is logged: the record is the truth and the next phase change publishes again.
func (r *RecruitmentReconciler) publishStatus(rec *kubemootv1alpha1.Recruitment) {
	if r.StatusPublisherIn == nil {
		return
	}
	id := mesh.Identity{Namespace: rec.Namespace, Crew: rec.Spec.Crew, Agent: recruitStatusSender}
	subject := id.LifecycleSubject(recruitStatusSignal)
	err := r.StatusPublisherIn(rec.Namespace).Publish(subject, map[string]any{
		"messageId":     uuid.NewString(),
		statusKeyThread: rec.Spec.ThreadID,
		"agentName":     recruitStatusSender,
		"messageType":   recruitStatusType,
		"content":       "",
		"channel":       mesh.BroadcastChannel,
		"timestamp":     time.Now().UTC().Format(time.RFC3339),
		statusKeyMetadata: map[string]any{
			"requestId": rec.Spec.RequestID, statusKeyThread: rec.Spec.ThreadID, jsonKeyPhase: string(rec.Status.Phase),
			"reason": rec.Status.Reason, statusKeyAgents: rec.Status.Agents, "crew": rec.Status.Crew,
		},
	})
	if err != nil {
		logf.Log.WithName("recruitment").Error(fmt.Errorf("publishing the status of %s: %w", rec.Name, err), "the coordinator is not told")
	}
}

// StatusPublishers adapts a bus pool to the publisher of a namespace's account.
func StatusPublishers(pool interface {
	In(namespace string) *kubemootnats.Publisher
}) func(string) busPublisher {
	return func(ns string) busPublisher { return pool.In(ns) }
}
