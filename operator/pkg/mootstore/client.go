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

// ErrExists is returned by a write in mode add when the scope already holds a fact with the id (the
// store answered 409). ErrNoFact is returned by a write in mode edit when it holds none (404). Both also
// satisfy errors.Is(err, ErrStore).
var (
	ErrExists = fmt.Errorf("%w: the fact exists", ErrStore)
	ErrNoFact = fmt.Errorf("%w: no such fact", ErrStore)
)

// Write modes: the condition a write puts on the id, checked and applied by the store in one atomic step.
const (
	// ModeAny creates the fact, or merges or replaces the one that is there.
	ModeAny = ""
	// ModeAdd creates the fact and fails with ErrExists when it is there.
	ModeAdd = "add"
	// ModeEdit changes the fact and fails with ErrNoFact when it is not there.
	ModeEdit = "edit"
)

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

// keyScope is the JSON key of a request that names a scope.
const keyScope = "scope"

type scope struct {
	Scope string `json:"scope"`
	Ref   string `json:"ref,omitempty"`
	// Crew is the crew that owns a trial scope; it is set for no other scope.
	Crew string `json:"crew,omitempty"`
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

// EraseTrial forgets every fact of one trial's scope: the one the crew's agents wrote while the
// CrewFitness ran. It never reaches the crew's own scope. Erasing a trial that wrote nothing, or that
// never existed, removes nothing and is not an error.
func (c *Client) EraseTrial(ctx context.Context, crew, trial string) error {
	var out Erased
	return c.post(ctx, "/v1/erase/scope", map[string]scope{keyScope: {Scope: ScopeTrial, Ref: trial, Crew: crew}}, &out)
}

// The memory scopes: the Moot's, a crew's, a person's and a fitness trial's.
const (
	ScopeMoot   = "moot"
	ScopeCrew   = "crew"
	ScopePerson = "person"
	// ScopeTrial is the scope of one CrewFitness run: its ref is the CrewFitness name and it is owned
	// by the crew under test.
	ScopeTrial = "trial"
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
	// ExpiresAt is when the fact ages out unless it is used again; nil when it never does.
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
}

// AdminConversation is the conversation an administrator's edit names as its source, so a fact written by
// hand has the conversation a Moot or crew fact must name, and erasing a real conversation never reaches it.
const AdminConversation = "admin-edit"

// WriteResult is the store's receipt for a written fact: accepted, merged (same text), replaced (other
// text) or rejected, with the reason it gives for a rejection.
type WriteResult struct {
	Status string `json:"status"`
	Reason string `json:"reason"`
}

// Write adds or replaces one fact of the Moot's or a crew's scope, as an administrator's edit. The
// store applies its data rule and may reject the fact: the receipt says so. mode is ModeAny, ModeAdd or
// ModeEdit; the store checks it and writes in one step, so of a concurrent add and edit only one wins.
func (c *Client) Write(
	ctx context.Context, kind, ref, id, text string, attributes map[string]string, mode string,
) (WriteResult, error) {
	body := map[string]any{
		keyScope: scope{Scope: kind, Ref: ref},
		"fact": map[string]any{
			"id": id, "text": text, "attributes": attributes,
			"source": map[string]string{"conversationId": AdminConversation},
		},
	}
	if mode != ModeAny {
		body["mode"] = mode
	}
	var out WriteResult
	err := c.post(ctx, "/v1/memory/write", body, &out)
	return out, err
}

// DeleteFact removes one fact of the Moot's or a crew's scope by id and reports whether there was one.
func (c *Client) DeleteFact(ctx context.Context, kind, ref, id string) (bool, error) {
	var out struct {
		Deleted bool `json:"deleted"`
	}
	err := c.post(ctx, "/v1/memory/delete", map[string]any{keyScope: scope{Scope: kind, Ref: ref}, "id": id}, &out)
	return out.Deleted, err
}

// Forgotten returns the ids, of those asked about, that an erasure removed from the Moot's or a crew's
// scope. The store keeps a content-free forgotten record of every erased fact and refuses to write it
// again; this is how an import's dry run learns that, and how a real run reports it before writing.
func (c *Client) Forgotten(ctx context.Context, kind, ref string, ids []string) ([]string, error) {
	var out struct {
		Forgotten []string `json:"forgotten"`
	}
	err := c.post(ctx, "/v1/memory/forgotten", map[string]any{keyScope: scope{Scope: kind, Ref: ref}, "ids": ids}, &out)
	return out.Forgotten, err
}

// AppendAudit records an action in the store's content-free audit trail: an action name and object ids
// (never text), by a principal the store keeps only as a keyed hash.
func (c *Client) AppendAudit(ctx context.Context, principal, action string, objects []string) error {
	body := map[string]any{"principal": principal, "action": action, "objects": objects}
	return c.post(ctx, "/v1/audit/append", body, &struct{}{})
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
	err := c.post(ctx, "/v1/memory/export", map[string]scope{keyScope: {Scope: kind, Ref: ref}}, &out)
	return out.Facts, err
}

// EraseScope deletes every fact of one scope by its prefix and follows no source into another.
func (c *Client) EraseScope(ctx context.Context, kind, ref string) (Erased, error) {
	var out Erased
	err := c.post(ctx, "/v1/erase/scope", map[string]scope{keyScope: {Scope: kind, Ref: ref}}, &out)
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
		return statusError(resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, maxAnswer)).Decode(into)
}

// statusError is the error for a status that is not a success: the two a write's mode answers are named.
func statusError(code int) error {
	switch code {
	case http.StatusConflict:
		return ErrExists
	case http.StatusNotFound:
		return ErrNoFact
	}
	if code == http.StatusBadRequest || code == http.StatusForbidden {
		return fmt.Errorf("%w: %w: status %d", ErrStore, ErrRejected, code)
	}
	return fmt.Errorf("%w: status %d", ErrStore, code)
}

// ErrRejected marks a request the store refuses for what it is (400 or 403, such as a scope kind an
// older store does not know): asking again is refused again, unlike an outage.
var ErrRejected = errors.New("the Moot store refused the request")
