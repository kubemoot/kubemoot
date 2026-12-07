// Package api is the Moot store's HTTP API: JSON over POST, one versioned path
// per operation of the contract, every caller a verified workload.
//
// Nothing about a person or a question is logged: a request is logged by
// method, path, status and the caller's component and crew only. Principals
// travel in request bodies, never in paths or query strings, so no access log
// or proxy records one.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"

	"github.com/kubemoot/kubemoot/moot-store/internal/store"
	"github.com/kubemoot/kubemoot/moot-store/internal/workload"
	"github.com/kubemoot/kubemoot/operator/pkg/identity"
)

// MaxBody bounds a request body.
const MaxBody = 1 << 20

// Pinger is the readiness check a backend may offer. It is not part of the
// data contract: it asks only whether the backend can be reached.
type Pinger interface {
	Ping(ctx context.Context) error
}

// Handler serves the API over one store.
type Handler struct {
	store    store.Store
	verifier workload.WorkloadVerifier
	log      *slog.Logger
	mux      *http.ServeMux
	persons  func() *identity.PersonVerifier
}

// Option configures the handler.
type Option func(*Handler)

// WithPersonAssertions makes the handler accept an agent runtime's person-scope request only with
// an assertion the Moot's door signed for that person, checked by v. Without it an agent runtime
// gets no person scope at all: the store never takes a runtime's word for who a person is.
func WithPersonAssertions(v *identity.PersonVerifier) Option {
	return WithPersonKeySource(func() *identity.PersonVerifier { return v })
}

// WithPersonKeySource is WithPersonAssertions for a verifier that changes while the store runs: the
// operator may make or repair the door's key after the store started. A nil answer means no key,
// and no runtime gets a person scope.
func WithPersonKeySource(current func() *identity.PersonVerifier) Option {
	return func(h *Handler) { h.persons = current }
}

// New builds the handler and registers every route.
func New(s store.Store, v workload.WorkloadVerifier, log *slog.Logger, opts ...Option) *Handler {
	h := &Handler{store: s, verifier: v, log: log, mux: http.NewServeMux()}
	for _, o := range opts {
		o(h)
	}
	h.mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	h.mux.HandleFunc("GET /readyz", h.ready)
	h.mux.HandleFunc("GET /v1/capabilities", h.capabilities)
	h.conversations()
	h.memory()
	h.records()
	h.erasure()
	return h
}

// ServeHTTP implements http.Handler.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) { h.mux.ServeHTTP(w, r) }

func (h *Handler) ready(w http.ResponseWriter, r *http.Request) {
	if p, ok := h.store.(Pinger); ok {
		if err := p.Ping(r.Context()); err != nil {
			http.Error(w, "store unavailable", http.StatusServiceUnavailable)
			return
		}
	}
	w.WriteHeader(http.StatusOK)
}

func (h *Handler) capabilities(w http.ResponseWriter, r *http.Request) {
	wl, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	if !allowed(wl, opCapabilities, "") {
		h.refuse(w, r, wl)
		return
	}
	c := h.store.Capabilities()
	writeJSON(w, http.StatusOK,
		capabilitiesResponse{SemanticRecall: c.SemanticRecall, VectorDim: c.VectorDim, People: c.People})
}

// authenticate verifies the caller or answers the request itself.
func (h *Handler) authenticate(w http.ResponseWriter, r *http.Request) (workload.Workload, bool) {
	wl, err := h.verifier.Verify(r)
	switch {
	case err == nil:
		return wl, true
	case errors.Is(err, workload.ErrUnauthenticated):
		writeError(w, http.StatusUnauthorized, workload.ErrUnauthenticated.Error())
	case errors.Is(err, workload.ErrUnknownWorkload):
		writeError(w, http.StatusForbidden, workload.ErrUnknownWorkload.Error())
	default:
		h.log.Warn("caller verification failed", "path", r.URL.Path)
		writeError(w, http.StatusServiceUnavailable, workload.ErrVerifierUnavailable.Error())
	}
	return workload.Workload{}, false
}

func (h *Handler) refuse(w http.ResponseWriter, r *http.Request, wl workload.Workload) {
	h.log.Info("refused", "path", r.URL.Path, "component", wl.Component, "crew", wl.Crew)
	writeError(w, http.StatusForbidden, "this caller may not make this request")
}

// fail maps a store error to a status. An unreachable store is 503 so callers
// fail closed; nothing from the error reaches the caller beyond its class.
func (h *Handler) fail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "not found")
	case errors.Is(err, store.ErrExists):
		writeError(w, http.StatusConflict, "already exists")
	case errors.Is(err, store.ErrInvalid), errors.Is(err, store.ErrBadVector):
		writeError(w, http.StatusBadRequest, "invalid request")
	case errors.Is(err, store.ErrUnavailable):
		h.log.Warn("store unavailable", "path", r.URL.Path)
		writeError(w, http.StatusServiceUnavailable, "the store is unavailable")
	default:
		h.log.Error("store error", "path", r.URL.Path, "error", err.Error())
		writeError(w, http.StatusInternalServerError, "internal error")
	}
}

func decode(w http.ResponseWriter, r *http.Request, into any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, MaxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(into); err != nil {
		status := http.StatusBadRequest
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			status = http.StatusRequestEntityTooLarge
		}
		writeError(w, status, "the request body is not valid")
		return false
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "the request body is not valid")
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// endpoint is one POST operation: how to decide whether the caller may make it
// (from the verified workload and what the request names), and what it does.
type endpoint[Req, Resp any] struct {
	path      string
	authorize func(wl workload.Workload, req *Req) bool
	// bind fills what the caller's identity decides before the request is authorized; nil for most.
	bind func(wl workload.Workload, req *Req)
	call func(ctx context.Context, req *Req) (*Resp, error)
	// person names the person the request is for, "" when it is for none. An agent runtime's
	// request that names one needs the door's assertion for that person.
	person func(req *Req) string
}

// personOf is the person a request names, "" when the endpoint names none.
func personOf[Req any](f func(*Req) string, req *Req) string {
	if f == nil {
		return ""
	}
	return f(req)
}

func register[Req, Resp any](h *Handler, e endpoint[Req, Resp]) {
	h.mux.HandleFunc("POST "+e.path, func(w http.ResponseWriter, r *http.Request) {
		wl, ok := h.authenticate(w, r)
		if !ok {
			return
		}
		var req Req
		if !decode(w, r, &req) {
			return
		}
		if e.bind != nil {
			e.bind(wl, &req)
		}
		if !e.authorize(wl, &req) || !h.asserted(r, wl, personOf(e.person, &req)) {
			h.refuse(w, r, wl)
			return
		}
		resp, err := e.call(r.Context(), &req)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, resp)
	})
}

// anyOf authorizes by operation alone, for operations that name no crew.
func anyOf[Req any](op operation) func(workload.Workload, *Req) bool {
	return func(wl workload.Workload, _ *Req) bool { return allowed(wl, op, "") }
}

// asserted reports whether a request that names a person (who) carries the door's assertion for
// that person, when its caller is an agent runtime. The Moot-wide components (the gateway, the
// operator) authenticate people themselves, so they need none. Without a verifier, or with a
// missing, invalid or other person's assertion, the answer is no, and the log says which of those
// it was (never the token or the person).
func (h *Handler) asserted(r *http.Request, wl workload.Workload, who string) bool {
	if who == "" || wl.Component != workload.AgentRuntime {
		return true
	}
	reason := h.assertionRefusal(r, who)
	if reason != "" {
		h.log.Info("person assertion refused", "path", r.URL.Path, "component", wl.Component, "crew", wl.Crew,
			"reason", reason)
	}
	return reason == ""
}

// assertionRefusal says why the request's assertion does not stand for who, "" when it does.
func (h *Handler) assertionRefusal(r *http.Request, who string) string {
	var verifier *identity.PersonVerifier
	if h.persons != nil {
		verifier = h.persons()
	}
	token := r.Header.Get(identity.PersonAssertionHeader)
	switch {
	case verifier == nil:
		return "the store has no door key"
	case token == "":
		return "no assertion"
	}
	claims, err := verifier.Verify(token)
	switch {
	case err != nil:
		return "invalid assertion"
	case claims.Principal != who:
		return "assertion for another person"
	}
	return ""
}
