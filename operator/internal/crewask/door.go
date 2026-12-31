/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package crewask

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	logf "sigs.k8s.io/controller-runtime/pkg/log"
)

const (
	// doorAnswered names the status a door answered with, when that status ends the question.
	doorAnswered = "the door answered %d"
	// DefaultTokenFile is where a pod finds its ServiceAccount token.
	DefaultTokenFile = "/var/run/secrets/kubernetes.io/serviceaccount/token"
	// DefaultSafetyNet bounds one question. The normal path never reaches it: the stream ends on the
	// crew's own close message.
	DefaultSafetyNet = 15 * time.Minute

	pathDiscussions = "/api/v1/discussions/"
	eventSynthesis  = "synthesis"
	eventDone       = "done"
	eventError      = "error"
	headerAuth      = "Authorization"
	headerType      = "Content-Type"
	mimeJSON        = "application/json"
	// retryWait paces a re-opened stream, so a door that closes at once is never hit in a tight loop;
	// each re-opening that finds nothing new doubles it, up to retryWaitMax.
	retryWait    = time.Second
	retryWaitMax = 16 * time.Second
)

// DoorClient is the Asker that speaks the door's protocol over HTTP.
//
// The gateway's Java client (mcp-gateway DoorCrewAsker) speaks the same protocol and must stay in
// step with this one: both are tested against testdata/door-responses.json, so a change to how a
// door response maps to an answer or a reason changes that file and both suites.
type DoorClient struct {
	// DoorURL is the base URL of the door of a namespace, without a trailing slash.
	DoorURL func(namespace string) string
	// Token returns the bearer token to ask with, read at each question so a rotated token is used.
	// Nil, or an error, asks without one and the door decides.
	Token func() (string, error)
	// HTTP is the client for every call. It must have no overall timeout: the stream is long.
	HTTP *http.Client
	// SafetyNet bounds one question; zero means DefaultSafetyNet.
	SafetyNet time.Duration
}

// FileToken reads a bearer token from a file at each call.
func FileToken(path string) func() (string, error) {
	return func() (string, error) {
		raw, err := os.ReadFile(path)
		return strings.TrimSpace(string(raw)), err
	}
}

// Ask implements Asker.
func (c *DoorClient) Ask(ctx context.Context, crew Ref, question string) (string, error) {
	limit := c.SafetyNet
	if limit <= 0 {
		limit = DefaultSafetyNet
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()

	base := strings.TrimSuffix(c.DoorURL(crew.Namespace), "/") + pathDiscussions + url.PathEscape(crew.Name)
	token, err := c.bearer(ctx)
	if err != nil {
		return "", err
	}
	call := &doorCall{client: c.httpClient(), base: base, token: token}
	posted, err := call.post(ctx, question)
	if err != nil {
		return "", err
	}
	return call.follow(ctx, posted)
}

// bearer reads the token for one question. A token that cannot be read is reported as such and
// logged without its value; no question is sent, so the door is never blamed for it.
func (c *DoorClient) bearer(ctx context.Context) (string, error) {
	if c.Token == nil {
		return "", nil
	}
	token, err := c.Token()
	if err != nil {
		logf.FromContext(ctx).Error(err, "The ServiceAccount token could not be read")
		return "", tokenUnreadable("%v", err)
	}
	return token, nil
}

func (c *DoorClient) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{}
}

// doorCall is one question to one crew's route on a door.
type doorCall struct {
	client *http.Client
	base   string
	token  string
}

// posted is the door's answer to the question: the conversation, and when it was queued.
type posted struct {
	ConversationID string `json:"conversationId"`
	RequestedAt    string `json:"requestedAt"`
	// RequestID names the question's request; empty from a door that predates it.
	RequestID string `json:"requestId"`
}

func (d *doorCall) request(ctx context.Context, method, target string, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(body))
	if err != nil {
		return nil, unreachable("%v", err)
	}
	if body != nil {
		req.Header.Set(headerType, mimeJSON)
	}
	if d.token != "" {
		req.Header.Set(headerAuth, "Bearer "+d.token)
	}
	resp, err := d.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, noAnswer("the safety net ended the wait: %v", ctx.Err())
		}
		return nil, unreachable("%v", err)
	}
	if err := statusError(resp); err != nil {
		_ = resp.Body.Close()
		return nil, err
	}
	return resp, nil
}

// statusError maps a refused or failed HTTP status to the error a caller acts on.
func statusError(resp *http.Response) error {
	switch code := resp.StatusCode; {
	case code < http.StatusMultipleChoices:
		return nil
	case code == http.StatusUnauthorized || code == http.StatusForbidden:
		return refused(doorAnswered, code)
	case code == http.StatusNotFound || code == http.StatusTooManyRequests || code >= http.StatusInternalServerError:
		return unreachable(doorAnswered, code)
	default:
		return noAnswer(doorAnswered, code)
	}
}

// post queues the question. The conversation is incognito: a policy check is no person's memory.
func (d *doorCall) post(ctx context.Context, question string) (posted, error) {
	body, _ := json.Marshal(map[string]any{"message": question, "incognito": true})
	resp, err := d.request(ctx, http.MethodPost, d.base, body)
	if err != nil {
		return posted{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	var p posted
	if err := json.NewDecoder(resp.Body).Decode(&p); err != nil || p.ConversationID == "" {
		return posted{}, noAnswer("the door returned no conversation")
	}
	return p, nil
}

// streamEvent is the part of a stream event the asker reads.
type streamEvent struct {
	Type    string `json:"type"`
	Content string `json:"content"`
	Error   string `json:"error"`
	Outcome string `json:"outcome"`
}

// outcomeNoAnswer marks the synthesis of a turn the crew closed without an answer.
const outcomeNoAnswer = "no_answer"

// outcome is what one reading of the stream found.
type outcome struct {
	answer string
	done   bool
	failed string
	lastID string
}

// follow reads the conversation's stream until the crew closes the thread. A stream that ends first
// is asked about its state: a turn still running or queued is followed again, any other ends the call.
func (d *doorCall) follow(ctx context.Context, p posted) (string, error) {
	var answer, lastID string
	wait := retryWait
	for {
		out, err := d.readStream(ctx, p, lastID)
		if err != nil {
			return "", err
		}
		if out.answer != "" {
			answer = out.answer
		}
		if out.lastID != "" {
			lastID = out.lastID
		}
		if out.failed != "" {
			return "", noAnswer("%s", out.failed)
		}
		if out.done {
			return answered(answer)
		}
		if !d.stillWorking(ctx, p) {
			return answered(answer)
		}
		select {
		case <-ctx.Done():
			return "", noAnswer("the safety net ended the wait")
		case <-time.After(wait):
		}
		wait = min(wait*2, retryWaitMax)
	}
}

func answered(answer string) (string, error) {
	if strings.TrimSpace(answer) == "" {
		return "", noAnswer("the thread closed with no answer")
	}
	return answer, nil
}

// readStream reads one connection to the conversation's stream.
func (d *doorCall) readStream(ctx context.Context, p posted, lastID string) (outcome, error) {
	q := url.Values{"since": {p.RequestedAt}}
	if p.RequestID != "" {
		q.Set("requestId", p.RequestID)
	}
	if lastID != "" {
		q.Set("lastEventId", lastID)
	}
	resp, err := d.request(ctx, http.MethodGet, d.base+"/"+url.PathEscape(p.ConversationID)+"/stream?"+q.Encode(), nil)
	if err != nil {
		return outcome{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	return readEvents(resp.Body), nil
}

// readEvents reads server-sent events until the stream ends or the thread closes.
func readEvents(r io.Reader) outcome {
	var out outcome
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := sc.Text()
		if id, ok := strings.CutPrefix(line, "id:"); ok {
			out.lastID = strings.TrimSpace(id)
			continue
		}
		data, ok := strings.CutPrefix(line, "data:")
		if !ok {
			continue
		}
		var e streamEvent
		if json.Unmarshal([]byte(strings.TrimSpace(data)), &e) != nil {
			continue
		}
		if out.apply(e) {
			return out
		}
	}
	return out
}

// apply folds one event into the outcome and reports whether the stream is over.
func (o *outcome) apply(e streamEvent) bool {
	switch e.Type {
	case eventSynthesis:
		o.answer = e.Content
		if e.Outcome == outcomeNoAnswer {
			o.failed = "the crew closed the turn as not answered"
			return true
		}
	case eventDone:
		o.done = true
		return true
	case eventError:
		o.failed = e.Error
		if o.failed == "" {
			o.failed = "the crew reported an error"
		}
		return true
	}
	return false
}

// stillWorking reports whether the conversation has a turn that is running, queued or paused. An
// unreadable state counts as finished: the call ends instead of waiting on a door that cannot say.
func (d *doorCall) stillWorking(ctx context.Context, p posted) bool {
	resp, err := d.request(ctx, http.MethodGet, d.base+"/"+url.PathEscape(p.ConversationID)+"/state", nil)
	if err != nil {
		return false
	}
	defer func() { _ = resp.Body.Close() }()
	var s struct {
		State string `json:"state"`
	}
	if json.NewDecoder(resp.Body).Decode(&s) != nil {
		return false
	}
	return s.State == "running" || s.State == "queued" || s.State == "paused"
}
