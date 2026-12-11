/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

// Command bus-testserver starts a NATS server in operator mode with the full resolver and the
// accounts of an install, for the client test suites in other languages: namespace "team" holds
// crews alpha (agent scout) and bravo (agent ranger), namespace "other" holds a crew alpha too. It
// creates every crew's assets and durable consumers the way the operator does, mints every
// component's user from the production profiles, writes the credentials and a manifest.json to the
// directory, prints READY and the manifest path, and runs until its standard input closes.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"

	"github.com/kubemoot/kubemoot/operator/pkg/mesh"
	"github.com/kubemoot/kubemoot/operator/pkg/natsaccounts"
)

type crewSpec struct{ ns, crew, agent string }

const (
	nsTeam      = "team"
	nsOther     = "other"
	credTTL     = 24 * time.Hour
	pushWait    = 10 * time.Second
	jsReadyWait = 30 * time.Second
	capSlack    = 64 << 20
	namespaces  = 2
)

var crews = []crewSpec{{nsTeam, "alpha", "scout"}, {nsTeam, "bravo", "ranger"}, {nsOther, "alpha", "scout"}}

func main() {
	dir := flag.String("dir", "", "working directory (required)")
	flag.Parse()
	if *dir == "" {
		fmt.Fprintln(os.Stderr, "-dir is required")
		os.Exit(2)
	}
	if err := run(*dir); err != nil {
		fmt.Fprintln(os.Stderr, "bus-testserver:", err)
		os.Exit(1)
	}
}

func run(dir string) error {
	trust, err := natsaccounts.NewTrust()
	if err != nil {
		return err
	}
	auth, err := natsaccounts.NewAuthority(trust)
	if err != nil {
		return err
	}
	srv, err := startServer(dir, auth)
	if err != nil {
		return err
	}
	defer func() { srv.Shutdown(); srv.WaitForShutdown() }()
	creds, err := provision(dir, srv.ClientURL(), auth)
	if err != nil {
		return err
	}
	m := map[string]any{"url": srv.ClientURL(), "creds": creds, "log": filepath.Join(dir, "server.log")}
	b, _ := json.MarshalIndent(m, "", "  ")
	manifest := filepath.Join(dir, "manifest.json")
	if err = os.WriteFile(manifest, b, 0o600); err != nil {
		return err
	}
	fmt.Println("READY", manifest)
	_, _ = io.Copy(io.Discard, os.Stdin)
	return nil
}

// startServer runs the server from the same configuration text the chart gives the production one.
func startServer(dir string, auth *natsaccounts.Authority) (*server.Server, error) {
	conf := fmt.Sprintf("host: 127.0.0.1\nport: -1\nserver_name: bus-testserver\nlogfile: %q\n"+
		"jetstream: {store_dir: %q}\n%s", filepath.Join(dir, "server.log"), filepath.Join(dir, "js"),
		auth.Bundle().Config(filepath.Join(dir, "resolver")))
	confFile := filepath.Join(dir, "nats.conf")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	if err := os.WriteFile(confFile, []byte(conf), 0o600); err != nil {
		return nil, err
	}
	opts, err := server.ProcessConfigFile(confFile)
	if err != nil {
		return nil, err
	}
	srv, err := server.NewServer(opts)
	if err != nil {
		return nil, err
	}
	go srv.Start()
	if !srv.ReadyForConnections(20 * time.Second) {
		return nil, fmt.Errorf("the server did not become ready")
	}
	return srv, nil
}

// writer saves minted credentials under the directory and remembers where.
type writer struct {
	dir   string
	paths map[string]string
}

func (w *writer) write(key string, c natsaccounts.Creds) error {
	p := filepath.Join(w.dir, "creds", filepath.FromSlash(key)+".creds")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	w.paths[key] = p
	return os.WriteFile(p, c.File, 0o600)
}

// provision signs the accounts, pushes them, creates the assets and mints the users. The creds map is
// "<namespace>/<crew>/<component>" (an agent's components with "<agent>/" in front:
// "team/alpha/scout/agent"), "<namespace>/operator", "KUBEMOOT/observer" and so on, to the path of a
// .creds file.
func provision(dir, url string, auth *natsaccounts.Authority) (map[string]string, error) {
	w := &writer{dir: dir, paths: map[string]string{}}
	sys, err := connectSystem(url, auth)
	if err != nil {
		return nil, err
	}
	defer sys.Close()
	accounts, err := signAndPush(auth, sys)
	if err != nil {
		return nil, err
	}
	for name, acc := range accounts {
		if err = provisionAccount(url, name, acc, w); err != nil {
			return nil, err
		}
	}
	return w.paths, nil
}

func connectSystem(url string, auth *natsaccounts.Authority) (*nats.Conn, error) {
	c, err := auth.System().MintUser(natsaccounts.UserSpec{Name: "system",
		Permissions: natsaccounts.SystemPermissions(), TTL: credTTL})
	if err != nil {
		return nil, err
	}
	return nats.Connect(url, nats.UserJWTAndSeed(c.JWT, string(c.Seed)),
		nats.CustomInboxPrefix(natsaccounts.SystemInboxPrefix))
}

// signAndPush signs each namespace's account and the KUBEMOOT account (which imports every namespace's
// feed) and gives them to the resolver.
func signAndPush(auth *natsaccounts.Authority, sys *nats.Conn) (map[string]*natsaccounts.Account, error) {
	kmSeed, err := natsaccounts.NewAccountSeed()
	if err != nil {
		return nil, err
	}
	kmPub, err := natsaccounts.PublicKey(kmSeed)
	if err != nil {
		return nil, err
	}
	accounts := make(map[string]*natsaccounts.Account, namespaces+1)
	var feeds []natsaccounts.Import
	for _, ns := range []string{nsTeam, nsOther} {
		acc, imp, err := signNamespace(auth, ns, kmPub)
		if err != nil {
			return nil, err
		}
		accounts[ns], feeds = acc, append(feeds, imp...)
		if err = natsaccounts.Push(sys, acc.JWT, pushWait); err != nil {
			return nil, err
		}
	}
	km, err := auth.Account(kmSeed, natsaccounts.KubemootAccountSpec(1<<30, feeds))
	if err != nil {
		return nil, err
	}
	accounts[natsaccounts.KubemootAccountName] = km
	return accounts, natsaccounts.Push(sys, km.JWT, pushWait)
}

// namespaceCap is the storage cap of a namespace's account: what its assets reserve, with a little room.
// A server gives an account JetStream only when its cap fits in what is left of the server's file store
// after every other account's cap, so a cap far above the need leaves the last accounts without
// JetStream on a runner with a small disk.
func namespaceCap(ns string) int64 {
	n := natsaccounts.NamespaceReserved() + capSlack
	for _, c := range crews {
		if c.ns == ns {
			n += natsaccounts.DefaultAssetLimits().CrewReserved()
		}
	}
	return n
}

func signNamespace(auth *natsaccounts.Authority, ns, kmPub string) (*natsaccounts.Account,
	[]natsaccounts.Import, error) {
	seed, err := natsaccounts.NewAccountSeed()
	if err != nil {
		return nil, nil, err
	}
	acc, err := auth.Account(seed, natsaccounts.NamespaceAccountSpec(ns, namespaceCap(ns), kmPub, nil))
	if err != nil {
		return nil, nil, err
	}
	imp, err := natsaccounts.FeedImports(acc, ns, kmPub)
	return acc, imp, err
}

func provisionAccount(url, name string, acc *natsaccounts.Account, w *writer) error {
	all := mesh.Permissions{Publish: []string{">"}, Subscribe: []string{">"}}
	opCreds, err := acc.MintUser(natsaccounts.UserSpec{Name: "operator", Permissions: all, TTL: credTTL})
	if err != nil {
		return err
	}
	if err = w.write(name+"/operator", opCreds); err != nil {
		return err
	}
	nc, err := nats.Connect(url, nats.UserJWTAndSeed(opCreds.JWT, string(opCreds.Seed)))
	if err != nil {
		return err
	}
	defer nc.Close()
	if err = awaitJetStream(nc); err != nil {
		return fmt.Errorf("account %s: %w", name, err)
	}
	if name == natsaccounts.KubemootAccountName {
		return provisionCluster(context.Background(), nc, acc, w)
	}
	return provisionNamespace(context.Background(), nc, name, acc, w)
}

// awaitJetStream waits until the account's JetStream answers. The server enables JetStream in an
// account when it learns the account's claims, which is after the push is acknowledged, so a request
// made at once can find no responder. The operator's reconcile retries; this helper asks until the
// account answers. The deadline only ends a server that never will.
func awaitJetStream(nc *nats.Conn) error {
	js, err := nc.JetStream()
	if err != nil {
		return err
	}
	deadline := time.Now().Add(jsReadyWait)
	for {
		_, err = js.AccountInfo()
		if err == nil || time.Now().After(deadline) {
			return err
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func provisionCluster(ctx context.Context, nc *nats.Conn, acc *natsaccounts.Account, w *writer) error {
	if err := natsaccounts.EnsureClusterAssets(ctx, nc, natsaccounts.ClusterLimits{}); err != nil {
		return err
	}
	for _, comp := range mesh.ClusterComponents {
		c, err := acc.MintUser(natsaccounts.UserSpec{Name: comp, Permissions: mesh.ClusterPermissions(comp), TTL: credTTL})
		if err != nil {
			return err
		}
		if err = w.write(natsaccounts.KubemootAccountName+"/"+comp, c); err != nil {
			return err
		}
	}
	return nil
}

func provisionNamespace(ctx context.Context, nc *nats.Conn, ns string, acc *natsaccounts.Account, w *writer) error {
	if err := natsaccounts.EnsureNamespaceAssets(ctx, nc); err != nil {
		return err
	}
	var names []string
	for _, c := range crews {
		if c.ns != ns {
			continue
		}
		if err := provisionCrew(ctx, nc, acc, c, w); err != nil {
			return err
		}
		names = append(names, c.crew)
	}
	return mintDoor(acc, w, ns, names)
}

// mintDoor mints the user of the namespace's Moot door, the one gateway that serves its crews.
func mintDoor(acc *natsaccounts.Account, w *writer, ns string, crewNames []string) error {
	cr, err := acc.MintUser(natsaccounts.UserSpec{Name: "moot/door",
		Permissions: mesh.DoorPermissions(ns, crewNames), TTL: credTTL})
	if err != nil {
		return err
	}
	return w.write(ns+"/moot/door", cr)
}

func provisionCrew(ctx context.Context, nc *nats.Conn, acc *natsaccounts.Account, c crewSpec, w *writer) error {
	id := mesh.Identity{Namespace: c.ns, Crew: c.crew, Agent: c.agent, Role: "coordinator", Channels: []string{"analysis"}}
	if err := natsaccounts.EnsureCrewAssets(ctx, nc, c.ns, c.crew, natsaccounts.DefaultAssetLimits()); err != nil {
		return err
	}
	if err := natsaccounts.EnsureAgentConsumers(ctx, nc, id); err != nil {
		return err
	}
	for _, comp := range mesh.AgentComponents {
		if err := mintComponent(acc, w, fmt.Sprintf("%s/%s/%s/%s", c.ns, c.crew, c.agent, comp), id, comp); err != nil {
			return err
		}
	}
	for _, comp := range mesh.Components {
		if err := mintComponent(acc, w, fmt.Sprintf("%s/%s/%s", c.ns, c.crew, comp), id, comp); err != nil {
			return err
		}
	}
	return nil
}

func mintComponent(acc *natsaccounts.Account, w *writer, key string, id mesh.Identity, comp string) error {
	cr, err := acc.MintUser(natsaccounts.UserSpec{Name: id.Crew + "/" + comp,
		Permissions: id.CrewPermissions(comp), TTL: credTTL})
	if err != nil {
		return err
	}
	return w.write(key, cr)
}
