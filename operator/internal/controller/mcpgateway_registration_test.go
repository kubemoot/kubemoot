/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package controller

import (
	"context"
	"net"
	"net/http"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/event"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// refusedTransport sends every request to a local port that nothing listens on, so the error is the one a real
// connection attempt gives.
func refusedTransport(t *testing.T) http.RoundTripper {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := l.Addr().String()
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	return &http.Transport{DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, closed)
	}}
}

// withoutRevisionRoute answers as a gateway image that does not say which callers list it holds, so the
// timing under test does not depend on the callers list, and sends every other request on.
func withoutRevisionRoute(next http.RoundTripper) http.RoundTripper {
	return roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == callersRevisionPath {
			return reply(http.StatusNotFound, ""), nil
		}
		return next.RoundTrip(req)
	})
}

// registerOnce registers one ready server with a ready gateway that answers as the transport does, and returns when
// the gateway is reconciled again and how many servers its status lists.
func registerOnce(t *testing.T, transport http.RoundTripper) (time.Duration, int) {
	t.Helper()
	t.Setenv("OPERATOR_NAMESPACE", coreTestOperatorNS)
	scheme := gatewayScheme(t)
	gw := coreGateway(coreTestCrewNS, "gw", crewSelector, nil)
	token := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: gatewayAdminSecretName(gw), Namespace: gw.Namespace},
		Data:       map[string][]byte{gatewayAdminTokenKey: []byte("tok")},
	}
	cli := fake.NewClientBuilder().WithScheme(scheme).WithObjects(gw, token).WithStatusSubresource(gw).Build()
	r := &MCPGatewayReconciler{Client: cli, Scheme: scheme, HTTPClient: &http.Client{Transport: withoutRevisionRoute(transport)}}
	deployment := &appsv1.Deployment{Status: appsv1.DeploymentStatus{Replicas: 1, ReadyReplicas: 1}}
	servers := []kubemootv1alpha1.MCPServer{*coreServer(coreTestCrewNS, "own-mcp", true, crewLabel)}
	result, err := r.registerAndReport(context.Background(), gw, deployment, servers)
	if err != nil {
		t.Fatal(err)
	}
	return result.RequeueAfter, gw.Status.RegisteredServers
}

func TestAServerIsRegisteredSoonAfterAGatewayThatCouldNotBeConnectedTo(t *testing.T) {
	for name, c := range map[string]struct {
		transport  http.RoundTripper
		again      time.Duration
		registered int
	}{
		"refused connection": {refusedTransport(t), registrationRetry, 0},
		"gateway answers with an error": {roundTripFunc(func(*http.Request) (*http.Response, error) {
			return reply(http.StatusBadGateway, "no such server"), nil
		}), registrationSync, 0},
		"gateway answers too slowly": {roundTripFunc(func(*http.Request) (*http.Response, error) {
			return nil, context.DeadlineExceeded
		}), registrationSync, 0},
		"registered": {roundTripFunc(func(*http.Request) (*http.Response, error) {
			return reply(http.StatusCreated, "{}"), nil
		}), registrationSync, 1},
	} {
		t.Run(name, func(t *testing.T) {
			again, registered := registerOnce(t, c.transport)
			if again != c.again || registered != c.registered {
				t.Errorf("reconciled again after %v with %d registered, want %v with %d", again, registered, c.again, c.registered)
			}
		})
	}
}

func TestTriesAtAGatewayThatCannotBeConnectedToGetRarer(t *testing.T) {
	var waits registrationBackoff
	gw, other := types.NamespacedName{Namespace: "a", Name: "gw"}, types.NamespacedName{Namespace: "b", Name: "gw"}
	again := func(key types.NamespacedName, registration error) time.Duration {
		return waits.next(key, ctrl.Result{RequeueAfter: registrationSync}, registration).RequeueAfter
	}
	for _, want := range []time.Duration{2, 4, 8, 16, 32, 60, 60} {
		if got := again(gw, errGatewayNotConnected); got != want*time.Second {
			t.Errorf("waits %v, want %v", got, want*time.Second)
		}
	}
	if got := again(other, errGatewayNotConnected); got != registrationRetry {
		t.Errorf("another gateway waits %v, want %v", got, registrationRetry)
	}
	if got := again(gw, nil); got != registrationSync {
		t.Errorf("a connected gateway waits %v, want %v", got, registrationSync)
	}
	if got := again(gw, errGatewayNotConnected); got != registrationRetry {
		t.Errorf("after a connection the waits start at %v, want %v", got, registrationRetry)
	}
}

func TestGatewaysHearOfTheServerChangesTheyRegisterOn(t *testing.T) {
	p := serverChangesForGateways()
	up, down := coreServer(coreTestCrewNS, "own-mcp", true, crewLabel), coreServer(coreTestCrewNS, "own-mcp", false, crewLabel)
	respecified, relabeled := up.DeepCopy(), up.DeepCopy()
	respecified.Generation++
	relabeled.Labels = notOfferedLabels()
	if !p.Create(event.CreateEvent{Object: down}) || !p.Delete(event.DeleteEvent{Object: up}) {
		t.Error("a server that comes or goes is not heard of")
	}
	for name, c := range map[string]struct {
		before, after *kubemootv1alpha1.MCPServer
		want          bool
	}{
		"becomes ready": {down, up, true}, "new spec": {up, respecified, true}, "new labels": {up, relabeled, true},
		"a probe that changes nothing": {up, up.DeepCopy(), false},
	} {
		if got := p.Update(event.UpdateEvent{ObjectOld: c.before, ObjectNew: c.after}); got != c.want {
			t.Errorf("%s: got %v, want %v", name, got, c.want)
		}
	}
}

func TestAGatewayIsReconciledWhenItsServerBecomesReachable(t *testing.T) {
	up := coreServer(coreTestCrewNS, "own-mcp", true, crewLabel)
	down := coreServer(coreTestCrewNS, "own-mcp", false, crewLabel)
	moved := up.DeepCopy()
	moved.Status.Endpoint = "http://elsewhere:8080"
	noEndpoint := up.DeepCopy()
	noEndpoint.Status.Endpoint = ""
	for name, c := range map[string]struct {
		before, after *kubemootv1alpha1.MCPServer
		want          bool
	}{
		"becomes ready":                {down, up, true},
		"gets its endpoint":            {noEndpoint, up, true},
		"moves":                        {up, moved, true},
		"a probe that changes nothing": {up, up.DeepCopy(), false},
		"misses a probe":               {up, down, false},
		"ready without an endpoint":    {down, noEndpoint, false},
	} {
		if got := serverBecameReachable().Update(event.UpdateEvent{ObjectOld: c.before, ObjectNew: c.after}); got != c.want {
			t.Errorf("%s: got %v, want %v", name, got, c.want)
		}
	}
	p := serverBecameReachable()
	if p.Create(event.CreateEvent{Object: up}) || p.Delete(event.DeleteEvent{Object: up}) || p.Generic(event.GenericEvent{Object: up}) {
		t.Error("the spec filter decides on creates and deletes, not this one")
	}
	if p.Update(event.UpdateEvent{ObjectOld: &corev1.Secret{}, ObjectNew: up}) || p.Update(event.UpdateEvent{ObjectOld: up, ObjectNew: &corev1.Secret{}}) {
		t.Error("an object that is not an MCPServer passed")
	}
}
