/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

// Package mootstore is the operator's client of the Moot store's API: what a retiring crew
// leaves behind is moved to the Moot, and the rest of its scope is forgotten. It speaks the
// store's JSON over POST with the operator's projected ServiceAccount token, read on every
// request because the kubelet rotates it.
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
	return c.post(ctx, "/v1/erase/scope", map[string]scope{"scope": {Scope: "crew", Ref: crew}}, &struct{}{})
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
