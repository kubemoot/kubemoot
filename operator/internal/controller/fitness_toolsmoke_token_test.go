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
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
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
