package placement

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/kubemoot/kubemoot/agent-sidecar/internal/obs"
)

// Client calls the placement service over HTTP with a kept-alive connection. It sets no overall
// timeout: a placement may wait for capacity, and the caller's context ends the wait.
type Client struct {
	base string
	http *http.Client
}

// NewClient returns a client of the placement service at base (for example http://placement:8080).
func NewClient(base string) *Client {
	return &Client{base: base, http: &http.Client{Transport: obs.Transport(&http.Transport{
		MaxIdleConnsPerHost: 64, IdleConnTimeout: 90 * time.Second, ResponseHeaderTimeout: 0,
	}, "placement")}}
}

// waitPause is the least time between two placement attempts of a held call. The wait itself ends on the
// capacity counter changing; this floor is a safety net so a service that reports a change at once, or a
// counter that moves on every call, is never asked in a tight loop. It is not a poll interval.
var waitPause = 100 * time.Millisecond

func pause(ctx context.Context) error {
	t := time.NewTimer(waitPause)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// reply is a decoded service answer.
type reply struct {
	status int
	body   []byte
}

// Place implements Placer. A 200 is the placement; a 409 is a no-fit with its kind; a 409 that says every
// accelerator is busy is a call the client holds for capacity: onQueued is called once, and the client
// then waits on the service's capacity counter and asks again until the call is placed or refused for
// another reason. A transport error or a 5xx is ErrUnavailable.
func (c *Client) Place(ctx context.Context, r Request, onQueued func(string)) (Reply, error) {
	rep, err := c.placeOnce(ctx, r)
	if !isBusy(err) {
		return rep, err
	}
	return c.waitForRoom(ctx, r, onQueued)
}

func (c *Client) placeOnce(ctx context.Context, r Request) (Reply, error) {
	rep, err := c.do(ctx, http.MethodPost, routePlace, r.wire())
	if err != nil {
		return Reply{}, err
	}
	return decodePlace(rep)
}

// isBusy reports whether err is the service saying the call fits once capacity changes.
func isBusy(err error) bool {
	var nf *ErrNoFit
	return errors.As(err, &nf) && nf.busy
}

// waitForRoom holds a call that found no room: it tells the owner once, tells the service a call waits,
// then asks again each time the capacity counter changes. The wait ends on the answer or on ctx.
func (c *Client) waitForRoom(ctx context.Context, r Request, onQueued func(string)) (Reply, error) {
	if onQueued != nil {
		onQueued(KindAcceleratorBusy)
	}
	c.reportWait(ctx, r, true)
	defer c.reportWait(context.WithoutCancel(ctx), r, false)
	seen, err := c.capacity(ctx)
	for err == nil {
		rep, perr := c.placeOnce(ctx, r)
		if !isBusy(perr) {
			return rep, perr
		}
		if err = pause(ctx); err != nil {
			break
		}
		seen, err = c.awaitChange(ctx, seen)
	}
	return Reply{}, err
}

// reportWait adds or removes this call in the service's view of waiting demand. It is best effort: the
// view informs placement, and a lost report changes no answer.
func (c *Client) reportWait(ctx context.Context, r Request, active bool) {
	if len(r.Models) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, reportTimeout)
	defer cancel()
	_, _ = c.do(ctx, http.MethodPost, routeWaits, waitBody{Namespace: r.Namespace, Crew: r.Crew, Agent: r.Agent,
		Model: r.Models[0], Active: active})
}

// reportTimeout bounds a best-effort report; the normal path answers at once.
const reportTimeout = 5 * time.Second

// capacity reads the service's capacity change counter.
func (c *Client) capacity(ctx context.Context) (int64, error) {
	rep, err := c.do(ctx, http.MethodGet, routeCapacity, nil)
	if err != nil {
		return 0, err
	}
	return decodeVersion(http.MethodGet, routeCapacity, rep)
}

// awaitChange stays on the service's request until the counter differs from seen, and returns the counter.
func (c *Client) awaitChange(ctx context.Context, seen int64) (int64, error) {
	rep, err := c.do(ctx, http.MethodPost, routeAwait, awaitBody{Seen: seen})
	if err != nil {
		return 0, err
	}
	return decodeVersion(http.MethodPost, routeAwait, rep)
}

func decodeVersion(method, route string, rep reply) (int64, error) {
	if rep.status != http.StatusOK {
		// a wait the service forgot (410) or cannot hold is unavailable, so the call can run degraded
		return 0, &ErrUnavailable{Err: callError(method, route, rep.status, rep.body)}
	}
	var v capacityBody
	if err := json.Unmarshal(rep.body, &v); err != nil {
		return 0, &ErrUnavailable{Err: err}
	}
	return v.Version, nil
}

// statusError is the error of an answer the client cannot use: a 5xx is the service being unavailable.
func statusError(method, route string, rep reply) error {
	err := callError(method, route, rep.status, rep.body)
	if rep.status >= http.StatusInternalServerError {
		return &ErrUnavailable{Err: err}
	}
	return err
}

func decodePlace(rep reply) (Reply, error) {
	switch rep.status {
	case http.StatusOK:
		out, err := decodeReply(rep.body)
		if err != nil {
			return Reply{}, &ErrUnavailable{Err: err}
		}
		return out, nil
	case http.StatusConflict:
		if budget := parseBudget(rep.body); budget != nil {
			return Reply{}, budget
		}
		return Reply{}, parseNoFit(rep.body)
	default:
		return Reply{}, statusError(http.MethodPost, routePlace, rep)
	}
}

// budgetCode is the refusal code of a call a Moot's budget stops.
const budgetCode = "budget_exhausted"

// parseBudget reads a 409 that is the Moot's budget refusal; nil when it is any other 409.
func parseBudget(body []byte) *ErrBudgetExhausted {
	var e struct {
		Code      string `json:"code"`
		Dimension string `json:"dimension"`
		Used      int64  `json:"used"`
		Limit     int64  `json:"limit"`
		ResetsAt  string `json:"resetsAt"`
	}
	if json.Unmarshal(body, &e) != nil || e.Code != budgetCode {
		return nil
	}
	return &ErrBudgetExhausted{Dimension: e.Dimension, Used: e.Used, Limit: e.Limit, ResetsAt: e.ResetsAt}
}

// busyCodes are the refusal codes of a call that fits once capacity changes: the service's own code for
// "every accelerator is busy", and the stand-aside kind of the same state, current and deprecated.
var busyCodes = map[string]bool{codeNoFit: true, KindAcceleratorBusy: true, KindGPUBusyDeprecated: true}

// codeNoFit is the refusal code of a call no server has room for now.
const codeNoFit = "kubemoot_no_fit"

// parseNoFit reads a 409. The kind is the body's kind, or the reason or the code when that is one of the
// kinds. The refusal is busy when its kind is accelerator-busy, or it names no kind and carries the
// service's busy code.
func parseNoFit(body []byte) *ErrNoFit {
	var e struct {
		Code   string `json:"code"`
		Kind   string `json:"kind"`
		Reason string `json:"reason"`
	}
	_ = json.Unmarshal(body, &e)
	out := &ErrNoFit{Kind: CanonicalKind(e.Kind), Reason: e.Reason}
	for _, candidate := range []string{e.Reason, e.Code} {
		if out.Kind != "" {
			break
		}
		switch kind := CanonicalKind(candidate); kind {
		case KindModelTooLarge, KindAcceleratorBusy, KindPromptTooLarge, KindUnknownFootprint:
			out.Kind = kind
		}
	}
	out.busy = out.Kind == KindAcceleratorBusy || (out.Kind == "" && busyCodes[e.Code])
	return out
}

// Release implements Placer.
func (c *Client) Release(ctx context.Context, r Release) error {
	if r.Ticket == "" {
		return nil
	}
	return c.send(ctx, routeRelease, r)
}

// Report implements Reporter: the usage of a call that held no ticket.
func (c *Client) Report(ctx context.Context, o Outcome) error {
	return c.send(ctx, routeOutcomes, o)
}

// Plan implements Planner.
func (c *Client) Plan(ctx context.Context, r PlanRequest) error {
	return c.send(ctx, fmt.Sprintf(routePlan, url.PathEscape(r.ThreadID)), r.wire())
}

// send posts a body to a route that answers a 2xx with nothing the caller reads.
func (c *Client) send(ctx context.Context, route string, v any) error {
	rep, err := c.do(ctx, http.MethodPost, route, v)
	if err != nil {
		return err
	}
	if !isSuccess(rep.status) {
		return callError(http.MethodPost, route, rep.status, rep.body)
	}
	return nil
}

// do sends one request; a transport failure is ErrUnavailable.
func (c *Client) do(ctx context.Context, method, path string, v any) (reply, error) {
	var body io.Reader
	if v != nil {
		payload, err := json.Marshal(v)
		if err != nil {
			return reply{}, err
		}
		body = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return reply{}, err
	}
	if v != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return reply{}, ctx.Err()
		}
		return reply{}, &ErrUnavailable{Err: err}
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return reply{}, &ErrUnavailable{Err: err}
	}
	return reply{status: resp.StatusCode, body: data}, nil
}
