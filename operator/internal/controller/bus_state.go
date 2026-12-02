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

	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/event"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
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
	moot := &kubemootv1alpha1.Moot{}
	moot.Namespace, moot.Name = namespace, kubemootv1alpha1.MootName
	select {
	case s.Changed <- event.GenericEvent{Object: moot}:
	default: // the Moot controller is behind; it reads the latest state when it runs
	}
}

// Forget drops a namespace's state when its account is gone.
func (s *BusStates) Forget(namespace string) {
	s.mu.Lock()
	delete(s.m, namespace)
	s.mu.Unlock()
}

func mootKey(namespace string) types.NamespacedName {
	return types.NamespacedName{Namespace: namespace, Name: kubemootv1alpha1.MootName}
}
