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
	"testing"
	"time"

	"github.com/nats-io/jwt/v2"
	"github.com/nats-io/nats.go"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/busacct"
)

func access(name, namespace string, d time.Duration, write bool) *kubemootv1alpha1.BusAccess {
	return &kubemootv1alpha1.BusAccess{ObjectMeta: metav1.ObjectMeta{Name: name},
		Spec: kubemootv1alpha1.BusAccessSpec{Namespace: namespace, Reason: "a thread stopped answering", Duration: &metav1.Duration{Duration: d}, Write: write}}
}

func (b *busRig) breakGlass(t *testing.T, ba *kubemootv1alpha1.BusAccess, now func() time.Time) *BusAccessReconciler {
	t.Helper()
	if err := b.kc.Create(context.Background(), ba); err != nil {
		t.Fatal(err)
	}
	return &BusAccessReconciler{Client: b.kc, Bus: b.mgr, OperatorNamespace: busOpNS, Now: now}
}

func (r *BusAccessReconciler) run(t *testing.T, name string) ctrl.Result {
	t.Helper()
	res, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: types.NamespacedName{Name: name}})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func credsConn(t *testing.T, b *busRig, creds []byte) (*nats.Conn, error) {
	t.Helper()
	tok, _ := jwt.ParseDecoratedJWT(creds)
	kp, _ := jwt.ParseDecoratedNKey(creds)
	seed, _ := kp.Seed()
	return nats.Connect(b.srv.URL, nats.UserJWTAndSeed(tok, string(seed)), nats.MaxReconnects(0))
}

// A break-glass credential reads the namespace's account, changes nothing, lives for the minutes
// asked, and stops working the moment the access ends.
func TestBreakGlassIsShortLivedReadOnlyAndRevokedAtTheEnd(t *testing.T) {
	b := newBusRig(t, teamNamespace(), teamCrew(busAlpha))
	b.reconcile(t)
	ba := access("bg1", busTeam, 20*time.Minute, false)
	clock := time.Now()
	r := b.breakGlass(t, ba, func() time.Time { return clock })
	if res := r.run(t, "bg1"); res.RequeueAfter <= 0 || res.RequeueAfter > 21*time.Minute {
		t.Errorf("requeue %v", res.RequeueAfter)
	}
	_ = b.kc.Get(context.Background(), types.NamespacedName{Name: "bg1"}, ba)
	wantActiveFor(t, ba, 20*time.Minute)
	creds := b.secret(t, busOpNS, "busaccess-bg1").Data[busacct.CredsKey]
	wantReadOnly(t, b, creds)

	// The access ends: the Secret goes, and the credential stops working even before its expiry.
	clock = clock.Add(time.Hour)
	r.run(t, "bg1")
	_ = b.kc.Get(context.Background(), types.NamespacedName{Name: "bg1"}, ba)
	if ba.Status.Phase != kubemootv1alpha1.BusAccessExpired {
		t.Fatalf("phase %s", ba.Status.Phase)
	}
	if err := b.kc.Get(context.Background(), types.NamespacedName{Namespace: busOpNS, Name: "busaccess-bg1"}, &corev1.Secret{}); err == nil {
		t.Error("the credential Secret outlives the access")
	}
	time.Sleep(1500 * time.Millisecond)
	if _, err := credsConn(t, b, creds); err == nil {
		t.Error("a copy of the credential still connects after the access ended")
	}
}

func wantActiveFor(t *testing.T, ba *kubemootv1alpha1.BusAccess, lifetime time.Duration) {
	t.Helper()
	if ba.Status.Phase != kubemootv1alpha1.BusAccessActive || ba.Status.UserKey == "" || ba.Status.ExpiresAt == nil {
		t.Fatalf("status %+v", ba.Status)
	}
	if left := time.Until(ba.Status.ExpiresAt.Time); left > lifetime || left < lifetime-time.Minute {
		t.Errorf("lifetime %v", left)
	}
}

// wantReadOnly connects with the credential and shows it lists and changes nothing.
func wantReadOnly(t *testing.T, b *busRig, creds []byte) {
	t.Helper()
	nc, err := credsConn(t, b, creds)
	if err != nil {
		t.Fatalf("the credential connects: %v", err)
	}
	defer nc.Close()
	js, _ := nc.JetStream(nats.MaxWait(time.Second))
	n := 0
	for range js.StreamNames() {
		n++
	}
	if n < 3 {
		t.Error("a break-glass reader lists the account's streams")
	}
	if _, err = js.Publish("kubemoot.discuss.team.alpha.broadcast.x", []byte("write")); err == nil {
		t.Error("a read-only credential published into the account")
	}
	if _, err = js.AddStream(&nats.StreamConfig{Name: "NOPE", Subjects: []string{"nope.>"}}); err == nil {
		t.Error("a read-only credential created a stream")
	}
}

func TestBreakGlassRefusesWhatItCannotServe(t *testing.T) {
	b := newBusRig(t, teamNamespace(), teamCrew(busAlpha))
	b.reconcile(t)
	for name, ba := range map[string]*kubemootv1alpha1.BusAccess{
		"too long":          access("long", busTeam, 2*time.Hour, false),
		"no such namespace": access(busNone, "absent", time.Minute, false),
	} {
		r := b.breakGlass(t, ba, nil)
		r.run(t, ba.Name)
		_ = b.kc.Get(context.Background(), types.NamespacedName{Name: ba.Name}, ba)
		if ba.Status.Phase != kubemootv1alpha1.BusAccessFailed || ba.Status.Message == "" {
			t.Errorf("%s: %+v", name, ba.Status)
		}
		if err := b.kc.Get(context.Background(), types.NamespacedName{Namespace: busOpNS, Name: "busaccess-" + ba.Name}, &corev1.Secret{}); err == nil {
			t.Errorf("%s: a credential was issued", name)
		}
	}
}

func TestBreakGlassWriteIsAskedForExplicitly(t *testing.T) {
	b := newBusRig(t, teamNamespace(), teamCrew(busAlpha))
	b.reconcile(t)
	ba := access("rw", busTeam, 5*time.Minute, true)
	r := b.breakGlass(t, ba, nil)
	r.run(t, "rw")
	nc, err := credsConn(t, b, b.secret(t, busOpNS, "busaccess-rw").Data[busacct.CredsKey])
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	js, _ := nc.JetStream(nats.MaxWait(time.Second))
	if _, err = js.Publish("kubemoot.discuss.team.alpha.broadcast.x", []byte("repair")); err != nil {
		t.Errorf("a write credential repairs: %v", err)
	}
}
