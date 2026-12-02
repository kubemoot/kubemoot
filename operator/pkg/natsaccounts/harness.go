/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package natsaccounts

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/nats-io/jwt/v2"
	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"

	"github.com/kubemoot/kubemoot/operator/pkg/mesh"
)

// Layout names where the crews' assets live inside the namespace account.
type Layout string

const (
	// LayoutShared is today's: one stream and one bucket per kind, keys and subjects carry the crew.
	LayoutShared Layout = "shared"
	// LayoutPerCrew gives every crew its own streams and buckets.
	LayoutPerCrew Layout = "crew"
)

// Crew is one crew of the spike namespace.
type Crew struct {
	Name, Agent string
}

// Env is a running spike server with its accounts, users and assets.
type Env struct {
	Server    *server.Server
	URL       string
	Dir       string
	Layout    Layout
	Namespace string
	Crews     []Crew
	Authority *Authority
	NS        *Account
	Kubemoot  *Account
	// Creds maps "<crew>/<component>", "operator", "observer", "sys" to a creds file path.
	Creds map[string]string

	resolver *server.MemAccResolver
}

// Identity is the mesh identity of a crew's agent.
func (e *Env) Identity(c Crew) mesh.Identity {
	return mesh.Identity{Namespace: e.Namespace, Crew: c.Name, Agent: c.Agent, Role: "coordinator",
		Channels: []string{"analysis"}}
}

// FeedSubject is the live-feed stream the namespace account exports.
func (e *Env) FeedSubject() string { return fmt.Sprintf("kubemoot.discuss.%s.>", e.Namespace) }

// FeedLocal is where the KUBEMOOT account's observer reads it.
func (e *Env) FeedLocal() string {
	return fmt.Sprintf("from.%s.kubemoot.discuss.%s.>", e.Namespace, e.Namespace)
}

// Start mints the authority, the namespace account, the KUBEMOOT account (operator, observer),
// starts an embedded nats-server in operator mode, and provisions the assets and users.
func Start(dir string, layout Layout, namespace string, crews []Crew) (*Env, error) {
	auth, err := NewAuthority()
	if err != nil {
		return nil, err
	}
	e := &Env{Dir: dir, Layout: layout, Namespace: namespace, Crews: crews, Authority: auth, Creds: map[string]string{}}
	feed := &jwt.Export{Name: "live-feed", Subject: jwt.Subject(e.FeedSubject()), Type: jwt.Stream, TokenReq: true}
	if e.NS, err = auth.MintAccount(namespace, AccountOptions{JetStream: true, Exports: []*jwt.Export{feed}}); err != nil {
		return nil, err
	}
	if e.Kubemoot, err = auth.MintAccount("KUBEMOOT", AccountOptions{JetStream: true}); err != nil {
		return nil, err
	}
	token, err := e.NS.Activation(e.Kubemoot, e.FeedSubject())
	if err != nil {
		return nil, err
	}
	if err = auth.ImportStream(e.Kubemoot, e.NS, e.FeedSubject(), e.FeedLocal(), token); err != nil {
		return nil, err
	}
	if err = e.startServer(); err != nil {
		return nil, err
	}
	if err = e.mintUsers(); err != nil {
		return nil, err
	}
	return e, e.provision()
}

func (e *Env) startServer() error {
	oc, err := jwt.DecodeOperatorClaims(e.Authority.OperatorJWT())
	if err != nil {
		return err
	}
	resolver := &server.MemAccResolver{}
	e.resolver = resolver
	for _, a := range []*Account{e.Authority.System, e.NS, e.Kubemoot} {
		if err = resolver.Store(a.Public, a.JWT); err != nil {
			return err
		}
	}
	opts := &server.Options{
		ServerName: "spike-s1", Host: "127.0.0.1", Port: -1, JetStream: true,
		StoreDir:         filepath.Join(e.Dir, "js"),
		TrustedOperators: []*jwt.OperatorClaims{oc},
		AccountResolver:  resolver,
		SystemAccount:    e.Authority.System.Public,
		LogFile:          filepath.Join(e.Dir, "server.log"),
		Debug:            false, Trace: false, Logtime: true,
	}
	s, err := server.NewServer(opts)
	if err != nil {
		return err
	}
	s.ConfigureLogger()
	go s.Start()
	if !s.ReadyForConnections(15 * time.Second) {
		return fmt.Errorf("nats-server not ready")
	}
	e.Server, e.URL = s, s.ClientURL()
	return nil
}

func (e *Env) writeCreds(key string, data []byte) error {
	p := filepath.Join(e.Dir, "creds", key+".creds")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	e.Creds[key] = p
	return os.WriteFile(p, data, 0o600)
}

func (e *Env) mintUsers() error {
	all := mesh.Permissions{Publish: []string{">"}, Subscribe: []string{">"}}
	own := func(acc *Account, key string, p mesh.Permissions) error {
		c, err := acc.MintUser(UserSpec{Name: key, Permissions: p, Expires: 24 * time.Hour})
		if err != nil {
			return err
		}
		return e.writeCreds(key, c)
	}
	// The operator's per-account connection: full inside the namespace account only.
	if err := own(e.NS, "operator", all); err != nil {
		return err
	}
	// The dashboard's observer: lives in the KUBEMOOT account and reads the imported live feed.
	// An empty allow list means "allow everything" in a NATS user's permissions, so the observer's
	// publish list names its own inbox only.
	obs := mesh.Permissions{Publish: []string{"_INBOX.observer.>"}, Subscribe: []string{e.FeedLocal(), "_INBOX.observer.>"}}
	if err := own(e.Kubemoot, "observer", obs); err != nil {
		return err
	}
	if err := own(e.Authority.System, "sys", all); err != nil {
		return err
	}
	for _, c := range e.Crews {
		id := e.Identity(c)
		for _, comp := range []string{mesh.ComponentAgent, mesh.ComponentSidecar, mesh.ComponentMaterializer} {
			if err := own(e.NS, c.Name+"/"+comp, e.permissions(id, comp)); err != nil {
				return err
			}
		}
	}
	return nil
}

// permissions is the profile a component gets in the layout. The shared layout gets the best
// narrowing the permission system allows over today's shared names.
func (e *Env) permissions(id mesh.Identity, comp string) mesh.Permissions {
	if e.Layout == LayoutPerCrew {
		return id.CrewPermissions(comp)
	}
	return sharedPermissions(id, comp)
}

var workspaceBuckets = []string{mesh.WorkspaceBucket}

func sharedPermissions(id mesh.Identity, comp string) mesh.Permissions {
	// Today's contract: the workspace write grant included (it holds STREAM.CREATE on the buckets).
	p := id.PermissionsFor(true)
	if comp != mesh.ComponentAgent {
		return p
	}
	prefix := fmt.Sprintf("%s.%s.", id.Namespace, id.Crew)
	mem := "kubemoot_crew_memory"
	p.Publish = append(p.Publish,
		// Writes and key-form reads narrowed to the crew's key prefix.
		fmt.Sprintf("$KV.%s.%s>", mem, prefix),
		fmt.Sprintf("$JS.API.DIRECT.GET.KV_%s.$KV.%s.%s>", mem, mem, prefix),
		// What KeyValue binding and KvKeys.list need: the whole stream's info, filter in the body.
		fmt.Sprintf("$JS.API.STREAM.INFO.KV_%s", mem),
		// The discussion stream, shared: consumers over it.
		"$JS.API.STREAM.INFO.KUBEMOOT_DISCUSS",
		"$JS.API.CONSUMER.CREATE.KUBEMOOT_DISCUSS", "$JS.API.CONSUMER.CREATE.KUBEMOOT_DISCUSS.>",
		"$JS.API.CONSUMER.DELETE.KUBEMOOT_DISCUSS.>", "$JS.API.CONSUMER.INFO.KUBEMOOT_DISCUSS.>",
		"$JS.FC.KUBEMOOT_DISCUSS.>")
	p.Publish = append(p.Publish, fmt.Sprintf("$JS.ACK.KUBEMOOT_DISCUSS.%s.>", id.AgentConsumerName()))
	// Reading an object bucket's list needs consumer info and delete on the bucket's stream; today's
	// workspace grants omit them, so the shared layout gets them here to be given its best case.
	for _, b := range workspaceBuckets {
		p.Publish = append(p.Publish, fmt.Sprintf("$JS.API.CONSUMER.INFO.OBJ_%s.>", b),
			fmt.Sprintf("$JS.API.CONSUMER.DELETE.OBJ_%s.>", b))
	}
	p.Subscribe = append(p.Subscribe, "_INBOX.>")
	return p
}

// provision creates the account's assets the way the operator would, over its own connection.
func (e *Env) provision() error {
	nc, err := e.Connect("operator")
	if err != nil {
		return err
	}
	defer nc.Close()
	js, err := nc.JetStream()
	if err != nil {
		return err
	}
	if e.Layout == LayoutShared {
		return e.provisionShared(js)
	}
	for _, c := range e.Crews {
		id := e.Identity(c)
		if err = e.provisionCrew(js, id); err != nil {
			return err
		}
	}
	return nil
}

func (e *Env) provisionShared(js nats.JetStreamContext) error {
	if _, err := js.AddStream(&nats.StreamConfig{Name: "KUBEMOOT_DISCUSS", Subjects: []string{"kubemoot.discuss.>"},
		Storage: nats.FileStorage}); err != nil {
		return err
	}
	for _, b := range []string{"kubemoot_crew_memory", "kubemoot_agent_state"} {
		if _, err := js.CreateKeyValue(&nats.KeyValueConfig{Bucket: b, History: 1, Storage: nats.FileStorage}); err != nil {
			return err
		}
	}
	if _, err := js.CreateObjectStore(&nats.ObjectStoreConfig{Bucket: "kubemoot_workspace", Storage: nats.FileStorage}); err != nil {
		return err
	}
	for _, c := range e.Crews {
		id := e.Identity(c)
		if err := e.ensureConsumers(js, id, "KUBEMOOT_DISCUSS"); err != nil {
			return err
		}
	}
	return nil
}

func (e *Env) provisionCrew(js nats.JetStreamContext, id mesh.Identity) error {
	if _, err := js.AddStream(&nats.StreamConfig{Name: id.CrewDiscussStream(),
		Subjects: []string{id.DiscussWildcard()}, Storage: nats.FileStorage}); err != nil {
		return err
	}
	for _, b := range []string{id.CrewMemoryBucket(), id.CrewStateBucket()} {
		if _, err := js.CreateKeyValue(&nats.KeyValueConfig{Bucket: b, History: 1, Storage: nats.FileStorage}); err != nil {
			return err
		}
	}
	if _, err := js.CreateObjectStore(&nats.ObjectStoreConfig{Bucket: id.CrewWorkspaceBucket(),
		Storage: nats.FileStorage}); err != nil {
		return err
	}
	return e.ensureConsumers(js, id, id.CrewDiscussStream())
}

// ensureConsumers creates the agent-runtime's and the sidecar's durable push consumers. The
// delivery subject sits under the component's own inbox prefix, the only subject it may
// subscribe to besides the discussion.
func (e *Env) ensureConsumers(js nats.JetStreamContext, id mesh.Identity, stream string) error {
	for _, c := range []struct {
		name, deliver string
		filters       []string
	}{
		{id.AgentConsumerName(), id.AgentDeliverSubject(), []string{id.DiscussWildcard()}},
		{id.ConsumerName(), id.InboxPrefix(mesh.ComponentSidecar) + ".deliver", id.DiscussFilters()},
	} {
		_, err := js.AddConsumer(stream, &nats.ConsumerConfig{Durable: c.name, DeliverPolicy: nats.DeliverNewPolicy,
			DeliverSubject: c.deliver, AckPolicy: nats.AckExplicitPolicy, AckWait: 30 * time.Second, MaxDeliver: 3,
			FilterSubjects: c.filters})
		if err != nil {
			return fmt.Errorf("consumer %s: %w", c.name, err)
		}
	}
	return nil
}

// Connect opens a connection with one of the creds files. inbox is the connection's reply prefix;
// empty means the client default.
func (e *Env) Connect(key string, opts ...nats.Option) (*nats.Conn, error) {
	return nats.Connect(e.URL, append([]nats.Option{nats.UserCredentials(e.Creds[key])}, opts...)...)
}

// Close stops the server.
func (e *Env) Close() {
	e.Server.Shutdown()
	e.Server.WaitForShutdown()
}

// AddAccount adds an account to the running server and returns it with one all-permission user's
// creds file key. imports run before the certificate is stored.
func (e *Env) AddAccount(name string, imports func(a *Authority, acc *Account) error) (string, error) {
	acc, err := e.Authority.MintAccount(name, AccountOptions{})
	if err != nil {
		return "", err
	}
	if imports != nil {
		if err = imports(e.Authority, acc); err != nil {
			return "", err
		}
	}
	if err = e.resolver.Store(acc.Public, acc.JWT); err != nil {
		return "", err
	}
	c, err := acc.MintUser(UserSpec{Name: name, Permissions: mesh.Permissions{Publish: []string{">"}, Subscribe: []string{">"}}})
	if err != nil {
		return "", err
	}
	key := "acct-" + name
	return key, e.writeCreds(key, c)
}
