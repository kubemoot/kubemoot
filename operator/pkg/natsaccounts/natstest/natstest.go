/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

// Package natstest starts a real nats-server in operator mode with the full resolver, configured
// from the same text the chart gives the production server, for tests that need accounts.
package natstest

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"

	"github.com/kubemoot/kubemoot/operator/pkg/natsaccounts"
)

// Server is a running server and the authority that signs its accounts.
type Server struct {
	URL       string
	Dir       string
	Authority *natsaccounts.Authority
	srv       *server.Server
	trust     natsaccounts.Trust
}

// Start trusts a new operator, starts the server and stops it when the test ends.
func Start(tb testing.TB) *Server { return StartWithStore(tb, 0) }

// StartWithStore is Start with the server's file store capped at maxFileStore bytes (zero leaves the
// server's default), so a test can fill it with account caps.
func StartWithStore(tb testing.TB, maxFileStore int64) *Server {
	tb.Helper()
	trust, err := natsaccounts.NewTrust()
	if err != nil {
		tb.Fatal(err)
	}
	auth, err := natsaccounts.NewAuthority(trust)
	if err != nil {
		tb.Fatal(err)
	}
	dir := tb.TempDir()
	conf := fmt.Sprintf("host: 127.0.0.1\nport: -1\nserver_name: test\nlogfile: %q\njetstream: {store_dir: %q%s}\n%s",
		filepath.Join(dir, "server.log"), filepath.Join(dir, "js"), storeCap(maxFileStore),
		auth.Bundle().Config(filepath.Join(dir, "resolver")))
	confFile := filepath.Join(dir, "nats.conf")
	if err = os.WriteFile(confFile, []byte(conf), 0o600); err != nil {
		tb.Fatal(err)
	}
	opts, err := server.ProcessConfigFile(confFile)
	if err != nil {
		tb.Fatal(err)
	}
	srv, err := server.NewServer(opts)
	if err != nil {
		tb.Fatal(err)
	}
	go srv.Start()
	if !srv.ReadyForConnections(15 * time.Second) {
		tb.Fatal("nats-server did not become ready")
	}
	tb.Cleanup(func() {
		srv.Shutdown()
		srv.WaitForShutdown()
		if tb.Failed() {
			logViolations(tb, filepath.Join(dir, "server.log"))
		}
	})
	return &Server{URL: srv.ClientURL(), Dir: dir, Authority: auth, srv: srv, trust: trust}
}

// System connects as the operator's system user.
func (s *Server) System(tb testing.TB) *nats.Conn {
	tb.Helper()
	creds, err := s.Authority.System().MintUser(natsaccounts.UserSpec{Name: "system", Tags: []string{"system"},
		Permissions: natsaccounts.SystemPermissions(), TTL: time.Hour})
	if err != nil {
		tb.Fatal(err)
	}
	nc, err := s.ConnectCreds(creds, nats.CustomInboxPrefix(natsaccounts.SystemInboxPrefix))
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(nc.Close)
	return nc
}

// ConnectCreds connects with minted credentials.
func (s *Server) ConnectCreds(c natsaccounts.Creds, opts ...nats.Option) (*nats.Conn, error) {
	return nats.Connect(s.URL, append([]nats.Option{
		nats.UserJWTAndSeed(c.JWT, string(c.Seed)), nats.Timeout(5 * time.Second),
	}, opts...)...)
}

// Push gives the server an account certificate over the system connection and waits for the
// resolver to have stored it.
func (s *Server) Push(tb testing.TB, acc *natsaccounts.Account) {
	tb.Helper()
	if err := natsaccounts.Push(s.System(tb), acc.JWT, 5*time.Second); err != nil {
		tb.Fatal(err)
	}
}

// logViolations shows the permission violations of the server's log: a refused call looks like a
// timeout to a client, so the log is the evidence of which subject was denied.
func logViolations(tb testing.TB, path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.Contains(line, "Violation") {
			tb.Log(line)
		}
	}
}

// Trust is the seeds the server was started with, for tests that load them the way the operator does.
func (s *Server) Trust() natsaccounts.Trust { return s.trust }

func storeCap(maxFileStore int64) string {
	if maxFileStore <= 0 {
		return ""
	}
	return fmt.Sprintf(", max_file_store: %d", maxFileStore)
}
