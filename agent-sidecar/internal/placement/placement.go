// Package placement is the sidecar's client of the placement service. The service decides, per
// model call, which server and model run it and hands out a ticket; the sidecar gives the ticket
// back when the call ends. The API (see the README) is the seam: the service can be replaced
// without a sidecar change.
package placement

import (
	"context"
	"errors"
	"fmt"
)

// The budget dimensions a refusal names, as the service writes them.
const (
	DimensionTokens      = "tokens"
	DimensionAccelerator = "acceleratorSeconds"
)

// The kinds of a call no server can take, as the service names them and as the bus names a
// capacity stand-aside.
const (
	KindModelTooLarge   = "model-too-large"
	KindAcceleratorBusy = "accelerator-busy"
	KindPromptTooLarge  = "prompt-too-large"
	// KindUnknownFootprint is a call whose models no server reports a size for and no name gives one: no
	// wait cures it, so the client never waits on it.
	KindUnknownFootprint = "unknown_footprint"
)

// KindGPUBusyDeprecated is the old name of KindAcceleratorBusy. A placement service older than this
// release still sends it; it is read as KindAcceleratorBusy and never sent on. Removed in the
// release after.
const KindGPUBusyDeprecated = "gpu-busy"

// CanonicalKind returns kind under its current name: the deprecated gpu-busy becomes accelerator-busy.
func CanonicalKind(kind string) string {
	if kind == KindGPUBusyDeprecated {
		return KindAcceleratorBusy
	}
	return kind
}

// Request asks where one model call runs. Models are the acceptable models, preferred first. Alias is
// the sidecar's own and is not sent. A call that finds no room is held by the client until capacity
// changes, and the caller's disconnect ends the wait.
type Request struct {
	Namespace string `json:"namespace,omitempty"`
	Crew      string `json:"crew"`
	Agent     string `json:"agent"`
	// ThreadID lets the service hand back the plan it made when the agent was selected.
	ThreadID     string   `json:"threadId,omitempty"`
	Phase        string   `json:"phase,omitempty"`
	Alias        string   `json:"-"`
	Models       []string `json:"models"`
	PromptTokens int64    `json:"promptTokens,omitempty"`
	// PromptChars is the prompt's size in characters; the service sizes the KV need from it.
	PromptChars     int64 `json:"promptChars,omitempty"`
	MaxOutputTokens int64 `json:"maxOutputTokens,omitempty"`
	MayUnload       bool  `json:"mayUnload"`
}

// Reply is where the call runs. Ticket is given back with Release when the call ends.
type Reply struct {
	Server   string   `json:"server"`
	Endpoint string   `json:"endpoint"`
	Model    string   `json:"model"`
	Reason   string   `json:"reason"`
	Ticket   string   `json:"ticket"`
	Queued   bool     `json:"queued"`
	ColdLoad bool     `json:"coldLoad"`
	Evicted  []string `json:"evicted"`
	// Degraded is set by the sidecar, never by the service: the call runs on the server the
	// operator bound because the service could not be reached.
	Degraded bool `json:"-"`
}

// Release gives a ticket back and reports how the call went, so the service can keep the
// performance history it keeps today. The service ignores fields it does not know.
type Release struct {
	Ticket string `json:"ticket"`
	// Namespace is the Moot the call belongs to; the service counts the usage against it when it no
	// longer remembers who claimed the ticket (a leader switch).
	Namespace        string `json:"namespace,omitempty"`
	OK               bool   `json:"ok"`
	PromptTokens     int64  `json:"promptTokens,omitempty"`
	CompletionTokens int64  `json:"completionTokens,omitempty"`
	DurationMs       int64  `json:"durationMs,omitempty"`
}

// Outcome reports a finished call that held no ticket (it ran on the bound server because the service
// could not place it), so the service still counts its usage against the Moot's budget. It names no
// server the service placed, and the service tells no placement statistic from it.
type Outcome struct {
	Namespace        string `json:"namespace"`
	OK               bool   `json:"ok"`
	PromptTokens     int64  `json:"promptTokens,omitempty"`
	CompletionTokens int64  `json:"completionTokens,omitempty"`
	DurationMs       int64  `json:"durationMs"`
}

// Reporter is implemented by a placer that takes the usage of calls that skipped placement.
type Reporter interface {
	Report(ctx context.Context, o Outcome) error
}

// PlanRequest asks the service to plan an agent's first call when the coordinator selects it, so
// a model can load while triage runs. The service holds the plan for the thread.
type PlanRequest struct {
	Namespace string   `json:"namespace,omitempty"`
	Crew      string   `json:"crew"`
	Agent     string   `json:"agent"`
	ThreadID  string   `json:"threadId"`
	Phase     string   `json:"phase,omitempty"`
	Models    []string `json:"models"`
	MayUnload bool     `json:"mayUnload"`
}

// ErrNoFit means no server has room for the call; Kind (one of the Kind constants, or empty
// when the service gave none) says why.
type ErrNoFit struct {
	Kind, Reason string
	// busy is set when the service says every accelerator is busy: the call fits once capacity changes.
	busy bool
}

func (e *ErrNoFit) Error() string { return "kubemoot_no_fit: " + e.Reason }

// ErrBudgetExhausted means the Moot has used its budget for this window, so the service placed
// nothing. It is the service's answer, never retried and never waited out.
type ErrBudgetExhausted struct {
	Dimension string
	Used      int64
	Limit     int64
	ResetsAt  string
}

// Error is the answer the caller reads: the figures, when the window resets, and that no model call was made.
func (e *ErrBudgetExhausted) Error() string {
	label := "call-seconds"
	if e.Dimension == DimensionTokens {
		label = "token"
	}
	return fmt.Sprintf("This Moot has used its %s budget for this window (%d of %d). The window resets at %s. "+
		"No model call was made for this question.", label, e.Used, e.Limit, e.ResetsAt)
}

// ErrUnavailable means the service could not be reached or failed; the call can run degraded.
type ErrUnavailable struct{ Err error }

func (e *ErrUnavailable) Error() string { return "placement service unavailable: " + e.Err.Error() }

// Unwrap exposes the cause.
func (e *ErrUnavailable) Unwrap() error { return e.Err }

// Placer is the seam the model door depends on. onQueued, when not nil, is called once with the
// reason when the service says the call must wait for capacity.
type Placer interface {
	Place(ctx context.Context, r Request, onQueued func(reason string)) (Reply, error)
	Release(ctx context.Context, r Release) error
}

// Planner is implemented by a placer that can plan ahead of the first call.
type Planner interface {
	Plan(ctx context.Context, r PlanRequest) error
}

// Endpoint is one model on one server, the floor the operator bound.
type Endpoint struct{ Server, Endpoint, Model string }

// Bound places every call on the server the operator bound for the alias: no service call, no
// ticket. It is the placer when the contract names no service.
type Bound struct {
	// Aliases maps an alias to its bound model; DefaultAlias is the one for an unknown alias.
	Aliases map[string]Endpoint
	Default string
}

func (b Bound) endpoint(alias string) (Endpoint, bool) {
	if e, ok := b.Aliases[alias]; ok {
		return e, true
	}
	e, ok := b.Aliases[b.Default]
	return e, ok
}

// Place implements Placer.
func (b Bound) Place(_ context.Context, r Request, _ func(string)) (Reply, error) {
	e, ok := b.endpoint(r.Alias)
	if !ok {
		return Reply{}, fmt.Errorf("no bound server for alias %q", r.Alias)
	}
	return Reply{Server: e.Server, Endpoint: e.Endpoint, Model: e.Model, Reason: "bound", Evicted: []string{}}, nil
}

// Release implements Placer; a bound call holds no ticket.
func (Bound) Release(context.Context, Release) error { return nil }

// Report implements Reporter; a bound agent has no service to tell.
func (Bound) Report(context.Context, Outcome) error { return nil }

// Fallback tries the service and, when it is unavailable, runs the call on the bound server and
// marks the reply degraded. A no-fit answer is the service's decision and is never overridden.
type Fallback struct {
	Primary Placer
	Bound   Bound
}

// Place implements Placer.
func (f Fallback) Place(ctx context.Context, r Request, onQueued func(string)) (Reply, error) {
	reply, err := f.Primary.Place(ctx, r, onQueued)
	var unavailable *ErrUnavailable
	if err == nil || !errors.As(err, &unavailable) {
		return reply, err
	}
	bound, berr := f.Bound.Place(ctx, r, nil)
	if berr != nil {
		return Reply{}, errors.Join(err, berr)
	}
	bound.Degraded = true
	bound.Reason = "bound: " + unavailable.Err.Error()
	return bound, nil
}

// Release implements Placer. A reply without a ticket (a degraded call) has nothing to release.
func (f Fallback) Release(ctx context.Context, r Release) error {
	if r.Ticket == "" {
		return nil
	}
	return f.Primary.Release(ctx, r)
}

// Report implements Reporter by reporting to the service when it can be reached.
func (f Fallback) Report(ctx context.Context, o Outcome) error {
	if r, ok := f.Primary.(Reporter); ok {
		return r.Report(ctx, o)
	}
	return nil
}

// Plan implements Planner by planning on the service when it can.
func (f Fallback) Plan(ctx context.Context, r PlanRequest) error {
	if p, ok := f.Primary.(Planner); ok {
		return p.Plan(ctx, r)
	}
	return nil
}

// Plan implements Planner; a bound agent has nothing to plan.
func (Bound) Plan(context.Context, PlanRequest) error { return nil }
