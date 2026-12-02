/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

// Package mootstore is the Moot-wide components' client of the Moot store's API (the operator and
// the discussion gateway): a retiring crew's facts are moved to the Moot, a scope is exported or
// erased, a conversation or a person is erased. It speaks the store's JSON over POST with the
// caller's projected ServiceAccount token, read on every request because the kubelet rotates it.
// The agent runtime has its own client (Java) for recall and write.
package mootstore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

// Environment names the chart sets when the install runs a Moot store.
const (
	EnvURL       = "MOOT_STORE_URL"
	EnvNamespace = "MOOT_STORE_NAMESPACE"
	EnvTokenFile = "MOOT_STORE_TOKEN_FILE"
)

// Audience is the audience of the projected ServiceAccount token every caller presents.
const Audience = "kubemoot-moot-store"

// DefaultTokenFile is where the chart projects the operator's token for the store.
const DefaultTokenFile = "/var/run/secrets/kubemoot-moot-store/token"

const maxAnswer = 1 << 20

// ErrStore is returned for any answer that is not a success. The body is never echoed.
var ErrStore = errors.New("the Moot store refused or could not answer")

// Client calls the store of one Moot.
type Client struct {
	base      string
	tokenFile string
	namespace string
	http      *http.Client
}

// New builds the client of the store at baseURL for the Moot in namespace.
func New(baseURL, namespace, tokenFile string) *Client {
	return &Client{
		base: strings.TrimRight(baseURL, "/"), namespace: namespace, tokenFile: tokenFile,
		http: &http.Client{Timeout: 30 * time.Second},
	}
}

// FromEnv builds the client the environment describes, or nil when the install runs no store.
func FromEnv(getenv func(string) string) *Client {
	url, ns := getenv(EnvURL), getenv(EnvNamespace)
	if url == "" || ns == "" {
		return nil
	}
	file := getenv(EnvTokenFile)
	if file == "" {
		file = DefaultTokenFile
	}
	return New(url, ns, file)
}

// Namespace is the Moot's namespace this store serves.
func (c *Client) Namespace() string { return c.namespace }

// URL is the store's base URL, for the pods of the Moot that call it.
func (c *Client) URL() string { return c.base }

// PodTokenFile is where a pod of the Moot (an agent runtime, the discussion gateway) gets the
// projected ServiceAccount token it presents to the store: audience Audience.
const PodTokenFile = "/var/run/secrets/kubemoot-moot-store/token"

type scope struct {
	Scope string `json:"scope"`
	Ref   string `json:"ref,omitempty"`
}

// Promote moves the retiring crew's facts to the Moot and returns how many moved. Only the crew's
// scope moves: nothing kept about a person is promoted.
func (c *Client) Promote(ctx context.Context, crew string) (int, error) {
	var out struct {
		Promoted int `json:"promoted"`
	}
	err := c.post(ctx, "/v1/memory/promote", map[string]string{"crew": crew}, &out)
	return out.Promoted, err
}

// EraseCrew forgets what is left of the crew's scope, such as a fact past its retention that the
// promotion did not move.
func (c *Client) EraseCrew(ctx context.Context, crew string) error {
	_, err := c.EraseScope(ctx, ScopeCrew, crew)
	return err
}

// The memory scopes: the Moot's, a crew's and a person's.
const (
	ScopeMoot   = "moot"
	ScopeCrew   = "crew"
	ScopePerson = "person"
)

// Fact is one live fact as the store exports it. It carries no sources and no vector.
type Fact struct {
	ID         string            `json:"id"`
	Text       string            `json:"text"`
	Attributes map[string]string `json:"attributes"`
	Scope      string            `json:"scope"`
	CreatedAt  time.Time         `json:"createdAt"`
	UpdatedAt  time.Time         `json:"updatedAt"`
	UsedAt     time.Time         `json:"usedAt"`
}

// Erased says what an erasure removed: facts deleted, and links removed from facts that survive.
type Erased struct {
	Conversations  int `json:"conversations"`
	Facts          int `json:"facts"`
	SourcesDropped int `json:"sourcesDropped"`
}

// Export returns every live fact of one scope, oldest first. A person's scope is the gateway's
// alone to export: the store refuses it for the operator.
func (c *Client) Export(ctx context.Context, kind, ref string) ([]Fact, error) {
	var out struct {
		Facts []Fact `json:"facts"`
	}
	err := c.post(ctx, "/v1/memory/export", map[string]scope{"scope": {Scope: kind, Ref: ref}}, &out)
	return out.Facts, err
}

// EraseScope deletes every fact of one scope by its prefix and follows no source into another.
func (c *Client) EraseScope(ctx context.Context, kind, ref string) (Erased, error) {
	var out Erased
	err := c.post(ctx, "/v1/erase/scope", map[string]scope{"scope": {Scope: kind, Ref: ref}}, &out)
	return out, err
}

// EraseConversation removes a conversation and the facts only it produced.
func (c *Client) EraseConversation(ctx context.Context, id string) (Erased, error) {
	var out Erased
	err := c.post(ctx, "/v1/erase/conversation", map[string]string{"id": id}, &out)
	return out, err
}

// ErasePrincipal removes everything derived from a person: conversations, person facts, facts only
// they produced, and their link from facts others also produced.
func (c *Client) ErasePrincipal(ctx context.Context, principal string) (Erased, error) {
	var out Erased
	err := c.post(ctx, "/v1/erase/principal", map[string]string{"principal": principal}, &out)
	return out, err
}

func (c *Client) post(ctx context.Context, path string, body, into any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	token, err := os.ReadFile(c.tokenFile)
	if err != nil {
		return fmt.Errorf("%w: the operator's token: %w", ErrStore, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+path, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrStore, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 != 2 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxAnswer))
		return fmt.Errorf("%w: status %d", ErrStore, resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, maxAnswer)).Decode(into)
}
