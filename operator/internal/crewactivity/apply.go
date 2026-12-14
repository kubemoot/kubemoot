/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

// Package crewactivity records what an ephemeral crew's discussions are doing, from the settle
// signals the operator already receives on the bus: which threads are open, when the last one
// closed, and how the write-up request of a retiring crew was answered. The runtime and the
// discussion gateway write nothing new: the operator reads their messages.
package crewactivity

import (
	"slices"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/bus"
)

// humanSender is the agent name of a person's message: only a person's reply reopens a thread.
const humanSender = "human"

// maxOpenThreads is the schema's bound on status.openThreads. A thread beyond it is not recorded:
// the crew has more open threads than anyone reads, and it is busy either way.
const maxOpenThreads = 256

// Apply folds one discussion message into the crew's status and reports whether the status changed.
// at is when the message was sent. Only the messages that open or settle a thread matter: a thread
// opens on thread_start and on a person's reply, and settles on thread_close. The synthesis of the
// retire request's thread is the crew's write-up. Redelivery is harmless: the open set and the
// timestamps absorb a message that is applied twice.
func Apply(status *kubemootv1alpha1.CrewStatus, msg *bus.DiscussionMessage, at time.Time) bool {
	at = at.Truncate(time.Second) // a status time keeps whole seconds, so redelivery finds the same value
	switch msg.MessageType {
	case bus.DiscussionMessageMessageTypeThreadStart:
		return open(status, msg.ThreadID, at)
	case bus.DiscussionMessageMessageTypeReply:
		if msg.AgentName == humanSender {
			return open(status, msg.ThreadID, at)
		}
	case bus.DiscussionMessageMessageTypeThreadClose:
		return settle(status, msg.ThreadID, at)
	case bus.DiscussionMessageMessageTypeSynthesis:
		return answer(status, msg.ThreadID, at)
	}
	return false
}

func open(status *kubemootv1alpha1.CrewStatus, thread string, at time.Time) bool {
	changed := touch(status, at)
	if thread != "" && !slices.Contains(status.OpenThreads, thread) && len(status.OpenThreads) < maxOpenThreads {
		status.OpenThreads = append(status.OpenThreads, thread)
		changed = true
	}
	return changed
}

func settle(status *kubemootv1alpha1.CrewStatus, thread string, at time.Time) bool {
	changed := touch(status, at)
	if i := slices.Index(status.OpenThreads, thread); i >= 0 {
		status.OpenThreads = slices.Delete(status.OpenThreads, i, i+1)
		changed = true
	}
	if ret := status.Retirement; ret != nil && ret.ThreadID == thread && ret.ClosedAt == nil {
		t := metav1.NewTime(at)
		ret.ClosedAt = &t
		changed = true
	}
	return changed
}

func answer(status *kubemootv1alpha1.CrewStatus, thread string, at time.Time) bool {
	ret := status.Retirement
	if ret == nil || ret.ThreadID != thread || ret.WrittenUpAt != nil {
		return false
	}
	t := metav1.NewTime(at)
	ret.WrittenUpAt = &t
	return true
}

// touch moves the last activity forward, never back, and reports whether it moved.
func touch(status *kubemootv1alpha1.CrewStatus, at time.Time) bool {
	if last := status.LastActivityTime; last != nil && !at.After(last.Time) {
		return false
	}
	t := metav1.NewTime(at)
	status.LastActivityTime = &t
	return true
}
