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
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

func smokeSuiteReconciler(t *testing.T, objs ...*corev1.Secret) *CrewFitnessSuiteReconciler {
	t.Helper()
	b := fake.NewClientBuilder().WithScheme(gatewayScheme(t))
	for _, o := range objs {
		b = b.WithObjects(o)
	}
	return &CrewFitnessSuiteReconciler{Client: b.Build()}
}

func TestTheToolSmokePresentsTheGatewaysAdminTokenAsTheOperator(t *testing.T) {
	gw := authzGatewayObject()
	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: gatewayAdminSecretName(gw), Namespace: authzNS},
		Data: map[string][]byte{gatewayAdminTokenKey: []byte("operator-secret")}}
	r := smokeSuiteReconciler(t, secret)
	token := r.smokeOperatorToken(context.Background(), gw)
	if token != "operator-secret" {
		t.Fatalf("token = %q", token)
	}
	var seen string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		seen = req.Header.Get("Authorization")
	}))
	defer srv.Close()
	resp, err := withAdminBearer(srv.Client(), token).Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if seen != "Bearer operator-secret" {
		t.Errorf("Authorization = %q", seen)
	}
}

func TestTheToolSmokeCallsAsBeforeWhenThereIsNoTokenToPresent(t *testing.T) {
	gw := authzGatewayObject()
	if got := smokeSuiteReconciler(t).smokeOperatorToken(context.Background(), gw); got != "" {
		t.Errorf("token = %q with no Secret", got)
	}
	noAdmin := authzGatewayObject()
	noAdmin.Spec.Implementation = "contextforge"
	if got := smokeSuiteReconciler(t).smokeOperatorToken(context.Background(), noAdmin); got != "" {
		t.Errorf("token = %q for a gateway with no admin port", got)
	}
}

func scopedSmokeGateway(t *testing.T) *kubemootv1alpha1.MCPGateway {
	t.Helper()
	gw := authzGatewayObject()
	gw.Status.Conditions = []metav1.Condition{{Type: ConditionToolAuthzReady, Status: metav1.ConditionTrue, Reason: reasonToolAuthzApplied}}
	return gw
}

func TestTheToolSmokeReportsAMissingOperatorTokenInsteadOfReadingA401AsAToolFailure(t *testing.T) {
	ctx := context.Background()
	servers := []kubemootv1alpha1.MCPServer{{ObjectMeta: metav1.ObjectMeta{Name: "files", Namespace: authzNS}}}
	scoped := scopedSmokeGateway(t)
	r := smokeSuiteReconciler(t)
	other := authzGatewayObject()
	other.Spec.Implementation = kubemootv1alpha1.ImplementationDocker
	if !gatewayTellsCallersApart(scoped) || !gatewayTellsCallersApart(authzGatewayObject()) || gatewayTellsCallersApart(other) {
		t.Fatal("every Kubemoot gateway tells callers apart, with or without the tool proxy")
	}
	if r.smokeOperatorToken(ctx, scoped) != "" {
		t.Fatal("the fixture must have no token")
	}
	rows := failEachServer(servers, toolSmokeNoTokenReason)
	if len(rows) != 1 || rows[0].Tool != toolSmokeListRow || !strings.Contains(rows[0].Error, "operator token unavailable") {
		t.Errorf("rows = %+v", rows)
	}
}

func TestTheToolSmokeOfAScopedGatewayWithNoTokenSecretNeverCallsTheGateway(t *testing.T) {
	scoped := scopedSmokeGateway(t)
	srv := smokeServer("files", smokeInput("t"))
	srv.Namespace = authzNS
	scoped.Namespace = authzNS
	called := false
	handler := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true })
	r := gateReconciler(t, handler, &srv, scoped)
	rows, err := r.smokeCrewTools(context.Background(), authzNS)
	if err != nil || len(rows) != 1 || !strings.Contains(rows[0].Error, "operator token unavailable") {
		t.Fatalf("rows = %+v err = %v", rows, err)
	}
	if called {
		t.Error("the smoke called the gateway with no token")
	}
}
