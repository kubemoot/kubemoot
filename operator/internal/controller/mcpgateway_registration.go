/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package controller

import (
	stderrors "errors"
	"net"
	"sync"
	"time"

	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/util/workqueue"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/predicate"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const (
	// registrationRetry is how soon registration is first tried again at a gateway that could not be connected to. A
	// pod is Ready a moment before its Service sends it connections, and until its servers are registered a gateway
	// lists no tools. The wait doubles with each further try, up to registrationSync.
	registrationRetry = 2 * time.Second
	// registrationSync is how often a ready gateway's registrations are made again.
	registrationSync = 60 * time.Second
)

// errGatewayNotConnected says that at least one server is not registered because no connection to the gateway opened.
var errGatewayNotConnected = stderrors.New("the gateway could not be connected to")

// neverConnected is true for an error of a request whose connection did not open (refused, no route, no such name).
// A gateway that answered with an error, or answered too slowly, was connected to: trying it again at once does not help.
func neverConnected(err error) bool {
	var op *net.OpError
	return stderrors.As(err, &op) && op.Op == "dial"
}

// registrationBackoff is how long each gateway that could not be connected to waits for its next try. The zero value
// is ready to use.
type registrationBackoff struct {
	once  sync.Once
	waits workqueue.TypedRateLimiter[types.NamespacedName]
}

func (b *registrationBackoff) limiter() workqueue.TypedRateLimiter[types.NamespacedName] {
	b.once.Do(func() {
		b.waits = workqueue.NewTypedItemExponentialFailureRateLimiter[types.NamespacedName](registrationRetry, registrationSync)
	})
	return b.waits
}

// next returns the reconcile result with the wait the outcome of the registration asks for: a growing one while the
// gateway cannot be connected to, else the one the result has.
func (b *registrationBackoff) next(gateway types.NamespacedName, result ctrl.Result, registration error) ctrl.Result {
	if !stderrors.Is(registration, errGatewayNotConnected) {
		b.forget(gateway)
		return result
	}
	result.RequeueAfter = b.limiter().When(gateway)
	return result
}

// forget starts the gateway's waits from the first one again.
func (b *registrationBackoff) forget(gateway types.NamespacedName) { b.limiter().Forget(gateway) }

// serverReachable is true for an MCPServer a gateway can register: ready, with an endpoint.
func serverReachable(s *kubemootv1alpha1.MCPServer) bool {
	return s.Status.Ready && s.Status.Endpoint != ""
}

// serverChangesForGateways passes the MCPServer events that change what a gateway registers: a new spec or labels, a
// server that comes or goes, and a server that becomes reachable.
func serverChangesForGateways() predicate.Predicate {
	return predicate.Or(predicate.GenerationChangedPredicate{}, predicate.LabelChangedPredicate{}, serverBecameReachable())
}

// serverBecameReachable passes the update that makes an MCPServer ready, or moves a ready one to another endpoint, so
// its gateway registers it then and not at its next periodic reconcile. The probe updates in between are dropped. A
// server that stops being ready is dropped too: one missed probe does not take its tools away.
func serverBecameReachable() predicate.Predicate {
	return predicate.Funcs{
		CreateFunc:  func(event.CreateEvent) bool { return false },
		DeleteFunc:  func(event.DeleteEvent) bool { return false },
		GenericFunc: func(event.GenericEvent) bool { return false },
		UpdateFunc: func(e event.UpdateEvent) bool {
			before, ok := e.ObjectOld.(*kubemootv1alpha1.MCPServer)
			if !ok {
				return false
			}
			after, ok := e.ObjectNew.(*kubemootv1alpha1.MCPServer)
			if !ok {
				return false
			}
			return serverReachable(after) && (!serverReachable(before) || before.Status.Endpoint != after.Status.Endpoint)
		},
	}
}
