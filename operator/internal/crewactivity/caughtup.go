/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package crewactivity

import (
	"sync"

	"sigs.k8s.io/controller-runtime/pkg/event"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/crewscope"
)

// CaughtUp says, per crew, whether the tracker has read everything its consumer held when it started.
// What a crew's status says of its activity is true only then: after an operator restart the status is
// as old as the last write, and a backlog of settle signals may still be waiting. It is the state the
// crew's reconcile waits on, so it needs no timer: when a crew catches up, an event wakes its reconcile.
// The zero value is not usable; make one with NewCaughtUp.
type CaughtUp struct {
	mu     sync.Mutex
	caught map[crewscope.Scope]bool
	events chan event.GenericEvent
}

// NewCaughtUp makes an empty registry: no crew is caught up.
func NewCaughtUp() *CaughtUp {
	return &CaughtUp{caught: map[crewscope.Scope]bool{}, events: make(chan event.GenericEvent, 64)}
}

// Is reports whether the crew's status has caught up with its discussion stream.
func (c *CaughtUp) Is(namespace, name string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.caught[crewscope.Scope{Namespace: namespace, Crew: name}]
}

// Reset marks the crew as behind: its consumer is new or came back, and its backlog is unread.
func (c *CaughtUp) Reset(scope crewscope.Scope) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.caught, scope)
}

// Mark records that the crew has caught up and wakes its reconcile. It does nothing when the crew
// already had.
func (c *CaughtUp) Mark(scope crewscope.Scope) {
	c.mu.Lock()
	already := c.caught[scope]
	c.caught[scope] = true
	c.mu.Unlock()
	if already {
		return
	}
	crew := &kubemootv1alpha1.Crew{}
	crew.Namespace, crew.Name = scope.Namespace, scope.Crew
	select {
	case c.events <- event.GenericEvent{Object: crew}:
	default: // the queue is full of wakes the reconciler has not taken yet; the state is already set
	}
}

// Events is the stream of crews that caught up, for the Crew controller to watch.
func (c *CaughtUp) Events() <-chan event.GenericEvent { return c.events }
