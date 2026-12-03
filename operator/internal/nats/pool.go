/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package nats

import (
	"context"
	"os"
	"sync"

	"github.com/nats-io/nats.go"

	"github.com/kubemoot/kubemoot/operator/pkg/bus"
	"github.com/kubemoot/kubemoot/operator/pkg/conversationexport"
	"github.com/kubemoot/kubemoot/operator/pkg/crewscope"
	"github.com/kubemoot/kubemoot/operator/pkg/natsaccounts"
	"github.com/kubemoot/kubemoot/operator/pkg/natsconn"
)

// Pool is the operator's connections to the bus: one to each namespace's account, and one to the
// KUBEMOOT account for the cluster-wide assets. A connection is made when first used, with a
// certificate the operator signs itself, so the operator reaches every account without any
// component holding a credential for more than one.
type Pool struct {
	url string
	// options returns the connection options that sign in to an account.
	options func(account string) []nats.Option
	// single replaces every account with one publisher: tests and a server with no accounts.
	single *Publisher

	mu   sync.Mutex
	pubs map[string]*Publisher
}

// NewPool creates a pool that connects to url. An empty url falls back to NATS_URL, and with
// neither set the pool is a no-op, like a Publisher with no server.
func NewPool(url string, options func(account string) []nats.Option) *Pool {
	if url == "" {
		url = os.Getenv("NATS_URL")
	}
	return &Pool{url: url, options: options, pubs: map[string]*Publisher{}}
}

// NewSinglePool wraps one publisher as a pool whose every account is that publisher.
func NewSinglePool(p *Publisher) *Pool { return &Pool{single: p} }

// In is the publisher of a namespace's account.
func (p *Pool) In(namespace string) *Publisher { return p.account(namespace) }

// Cluster is the publisher of the KUBEMOOT account.
func (p *Pool) Cluster() *Publisher { return p.account(natsaccounts.KubemootAccountName) }

func (p *Pool) account(name string) *Publisher {
	if p == nil {
		return nil
	}
	if p.single != nil {
		return p.single
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if pub, ok := p.pubs[name]; ok {
		return pub
	}
	conf := natsconn.FromEnv(os.Getenv)
	conf.URL = p.url
	pub := &Publisher{url: p.url, conf: conf, extra: p.options(name)}
	p.pubs[name] = pub
	return pub
}

// Configured reports whether there is a server to talk to.
func (p *Pool) Configured() bool {
	return p != nil && (p.single != nil && p.single.Configured() || p.url != "")
}

// Close closes every connection.
func (p *Pool) Close() {
	if p == nil {
		return
	}
	if p.single != nil {
		p.single.Close()
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, pub := range p.pubs {
		pub.Close()
	}
}

// RemoveCrewAssets deletes every stream, bucket and object store of a crew in its namespace's
// account. It does nothing when no server is configured.
func (p *Pool) RemoveCrewAssets(ctx context.Context, namespace, crew string) error {
	if !p.Configured() {
		return nil
	}
	nc, err := p.In(namespace).Connection()
	if err != nil {
		return err
	}
	return natsaccounts.DeleteCrewAssets(ctx, nc, namespace, crew)
}

// RemoveNamespaceAssets deletes every stream, KV bucket and object store in a namespace's account,
// so no JetStream file of it stays on the server's disk when the account is dropped next.
func (p *Pool) RemoveNamespaceAssets(ctx context.Context, namespace string) error {
	if !p.Configured() {
		return nil
	}
	nc, err := p.In(namespace).Connection()
	if err != nil {
		return err
	}
	return natsaccounts.DeleteAllAssets(ctx, nc)
}

// Forget closes and drops the connection to a namespace's account, which no longer exists, so a
// later account of the same name connects afresh.
func (p *Pool) Forget(namespace string) {
	if p == nil || p.single != nil {
		return
	}
	p.mu.Lock()
	pub := p.pubs[namespace]
	delete(p.pubs, namespace)
	p.mu.Unlock()
	if pub != nil {
		pub.Close()
	}
}

// OpenConversationExport is a builder of conversation exports over a namespace's account.
func (p *Pool) OpenConversationExport(namespace string) (*conversationexport.Builder, error) {
	return p.In(namespace).OpenConversationExport()
}

// ConversationOwner reads a conversation's owner record in its namespace's account.
func (p *Pool) ConversationOwner(ctx context.Context, scope crewscope.Scope, id string) (bus.Principal, bool, error) {
	return p.In(scope.Namespace).ConversationOwner(ctx, scope, id)
}
