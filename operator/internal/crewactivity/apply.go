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

// RetireSender is who sends the write-up request: the platform, no agent.
const RetireSender = "kubemoot"

// maxOpenThreads is the schema's bound on status.openThreads. A thread beyond it is counted in
// status.openThreadsOverflow, which keeps the crew busy: a crew with more open threads than the list holds
// never looks idle.
const maxOpenThreads = 256

// Apply folds one discussion message into the crew's status and reports whether the status changed.
// at is when the message was sent. Only the messages that open or settle a thread matter: a thread
// opens on thread_start and on a person's reply, and settles on thread_close. The write-up request's own
// thread is not the crew's activity: its messages are recorded as the retirement's answer and never as an
// open thread or a settled turn. Redelivery is harmless: the open set and the timestamps absorb a message
// that is applied twice.
func Apply(status *kubemootv1alpha1.CrewStatus, msg *bus.DiscussionMessage, at time.Time) bool {
	at = at.Truncate(time.Second) // a status time keeps whole seconds, so redelivery finds the same value
	if ret := status.Retirement; ret != nil && ret.ThreadID == msg.ThreadID {
		return applyRetireThread(ret, msg, at)
	}
	switch msg.MessageType {
	case bus.DiscussionMessageMessageTypeThreadStart:
		if isRetireRequest(msg) {
			return false // the operator's own request is never the crew's use, whether or not the status shows it yet
		}
		return open(status, msg.ThreadID, at)
	case bus.DiscussionMessageMessageTypeReply:
		if msg.AgentName == humanSender {
			return open(status, msg.ThreadID, at)
		}
	case bus.DiscussionMessageMessageTypeThreadClose:
		return settle(status, msg.ThreadID, at)
	}
	return false
}

// RetireKind is the metadata kind that marks the operator's write-up request.
const RetireKind = "retire"

// isRetireRequest says whether a thread_start is the operator's write-up request, by its metadata.
func isRetireRequest(msg *bus.DiscussionMessage) bool {
	return msg.AgentName == RetireSender && msg.Metadata["kind"] == RetireKind
}

// applyRetireThread records how the write-up request was answered: its synthesis, and the close of its thread.
func applyRetireThread(ret *kubemootv1alpha1.CrewRetirementStatus, msg *bus.DiscussionMessage, at time.Time) bool {
	t := metav1.NewTime(at)
	switch msg.MessageType {
	case bus.DiscussionMessageMessageTypeSynthesis:
		if ret.WrittenUpAt == nil {
			ret.WrittenUpAt = &t
			return true
		}
	case bus.DiscussionMessageMessageTypeThreadClose:
		if ret.ClosedAt == nil {
			ret.ClosedAt = &t
			return true
		}
	}
	return false
}

func openIndex(status *kubemootv1alpha1.CrewStatus, thread string) int {
	return slices.IndexFunc(status.OpenThreads, func(o kubemootv1alpha1.OpenThread) bool { return o.ID == thread })
}

func open(status *kubemootv1alpha1.CrewStatus, thread string, at time.Time) bool {
	changed := touch(status, at)
	if thread == "" || openIndex(status, thread) >= 0 {
		return changed
	}
	if len(status.OpenThreads) < maxOpenThreads {
		status.OpenThreads = append(status.OpenThreads, kubemootv1alpha1.OpenThread{ID: thread, Since: metav1.NewTime(at)})
	} else {
		status.OpenThreadsOverflow++
	}
	return true
}

func settle(status *kubemootv1alpha1.CrewStatus, thread string, at time.Time) bool {
	changed := touch(status, at)
	if i := openIndex(status, thread); i >= 0 {
		status.OpenThreads = slices.Delete(status.OpenThreads, i, i+1)
		return true
	}
	// A close for a thread not in the list changes no count: it may be a late or redelivered close, and the
	// overflow holds no ids to tell it from a thread past the list's bound. The overflow ends by the maximum
	// thread age instead.
	return changed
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
