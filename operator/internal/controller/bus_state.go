/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package controller

import (
	"sync"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/event"
)

// BusState is what the bus reconciler last observed of one namespace's account.
type BusState struct {
	Ready    bool
	Reason   string
	Message  string
	Account  string
	Cap      int64
	Reserved int64
}

// Reasons of the Bus condition.
const (
	BusReasonIsolated     = "Isolated"
	BusReasonTrustMissing = "TrustMissing"
	BusReasonFailed       = "AccountFailed"
	BusReasonPending      = "Pending"
)

// BusStates holds the state of every namespace's account and tells the Moot controller when one
// changes, so the Moot's Bus condition follows the account.
type BusStates struct {
	mu sync.Mutex
	m  map[string]BusState
	// Changed carries one event per namespace whose state changed; the Moot controller watches it.
	Changed chan event.GenericEvent
}

// NewBusStates creates an empty store.
func NewBusStates() *BusStates {
	return &BusStates{m: map[string]BusState{}, Changed: make(chan event.GenericEvent, 64)}
}

// Get returns a namespace's state, and false when none has been observed.
func (s *BusStates) Get(namespace string) (BusState, bool) {
	if s == nil {
		return BusState{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.m[namespace]
	return st, ok
}

// Set records a namespace's state and announces it when it changed.
func (s *BusStates) Set(namespace string, st BusState) {
	s.mu.Lock()
	old, had := s.m[namespace]
	s.m[namespace] = st
	s.mu.Unlock()
	if had && old == st {
		return
	}
	ev := event.GenericEvent{Object: &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: namespace}}}
	select {
	case s.Changed <- ev:
	default:
		// The Moot controller is behind: the announcement waits for room in its own goroutine, so a
		// change is never dropped and Set never blocks the bus reconciler.
		go func() { s.Changed <- ev }()
	}
}

// Forget drops a namespace's state when its account is gone.
func (s *BusStates) Forget(namespace string) {
	s.mu.Lock()
	delete(s.m, namespace)
	s.mu.Unlock()
}
