/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package natsaccounts_test

import (
	"context"
	"testing"
	"time"

	"github.com/nats-io/nats.go/jetstream"

	"github.com/kubemoot/kubemoot/operator/pkg/mesh"
	"github.com/kubemoot/kubemoot/operator/pkg/natsaccounts"
	"github.com/kubemoot/kubemoot/operator/pkg/natsaccounts/natstest"
)

const mib = int64(1 << 20)

// hasJetStream reports whether the account has JetStream on the running server: a user of the account
// asks for its account information.
func hasJetStream(t *testing.T, srv *natstest.Server, acc *natsaccounts.Account) bool {
	t.Helper()
	creds, err := acc.MintUser(natsaccounts.UserSpec{Name: "probe", TTL: time.Hour,
		Permissions: mesh.Permissions{Publish: []string{"$JS.API.>"}, Subscribe: []string{"_INBOX.>"}}})
	if err != nil {
		t.Fatal(err)
	}
	nc, err := srv.ConnectCreds(creds)
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	js, err := jetstream.New(nc)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, err = js.AccountInfo(ctx)
	return err == nil
}

// fill puts a stream in the account, as a namespace's crews do, so the account holds data when it is deleted.
func fill(t *testing.T, srv *natstest.Server, acc *natsaccounts.Account) {
	t.Helper()
	creds, err := acc.MintUser(natsaccounts.UserSpec{Name: "filler", TTL: time.Hour,
		Permissions: mesh.Permissions{Publish: []string{">"}, Subscribe: []string{"_INBOX.>"}}})
	if err != nil {
		t.Fatal(err)
	}
	nc, err := srv.ConnectCreds(creds)
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	js, err := jetstream.New(nc)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err = js.CreateStream(ctx, jetstream.StreamConfig{Name: "DATA", Subjects: []string{"data.>"},
		MaxBytes: 10 * mib}); err != nil {
		t.Fatal(err)
	}
	if _, err = js.Publish(ctx, "data.one", []byte("held")); err != nil {
		t.Fatal(err)
	}
}

func newAccount(t *testing.T, srv *natstest.Server, name string, cap int64) (*natsaccounts.Account, []byte) {
	t.Helper()
	seed, err := natsaccounts.NewAccountSeed()
	if err != nil {
		t.Fatal(err)
	}
	acc, err := srv.Authority.Account(seed, natsaccounts.AccountSpec{Name: name, DiskBytes: cap})
	if err != nil {
		t.Fatal(err)
	}
	srv.Push(t, acc)
	return acc, seed
}

// A deleted account keeps its storage cap in the running server until the server restarts. Releasing the
// cap before the delete frees the room at once, with no restart: the store fits two caps, a third is
// refused, and after one is released and deleted the third fits.
func TestAReleasedAccountFreesItsStorageCapInTheRunningServer(t *testing.T) {
	srv := natstest.StartWithStore(t, 250*mib)
	first, firstSeed := newAccount(t, srv, "first", 100*mib)
	second, _ := newAccount(t, srv, "second", 100*mib)
	fill(t, srv, first)
	fill(t, srv, second)
	if !hasJetStream(t, srv, first) || !hasJetStream(t, srv, second) {
		t.Fatal("the first two accounts fit the store and must have JetStream")
	}
	third, thirdSeed := newAccount(t, srv, "third", 100*mib)
	if hasJetStream(t, srv, third) {
		t.Fatal("the third account does not fit the store: the test proves nothing")
	}

	sys := srv.System(t)
	pub, _ := natsaccounts.PublicKey(firstSeed)
	if err := srv.Authority.ReleaseStorage(sys, 5*time.Second, firstSeed, "first"); err != nil {
		t.Fatal(err)
	}
	if err := srv.Authority.Delete(sys, 5*time.Second, pub); err != nil {
		t.Fatal(err)
	}
	// The third account is pushed again, as the operator does when it makes the next namespace. The extra
	// byte makes its certificate differ from the refused one, so the server takes it as a change.
	retry, err := srv.Authority.Account(thirdSeed, natsaccounts.AccountSpec{Name: "third", DiskBytes: 100*mib + 1})
	if err != nil {
		t.Fatal(err)
	}
	srv.Push(t, retry)
	if !hasJetStream(t, srv, retry) {
		t.Fatal("the released cap must be free for a new account, without a server restart")
	}
}
