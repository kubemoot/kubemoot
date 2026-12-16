package api

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"time"

	"github.com/kubemoot/kubemoot/operator/pkg/bus"
	operatorscope "github.com/kubemoot/kubemoot/operator/pkg/crewscope"
	"github.com/kubemoot/kubemoot/operator/pkg/identity"

	"github.com/kubemoot/kubemoot/discussion-gateway/internal/grants"
)

var (
	// errCrewUnavailable is the one answer for a crew that does not exist and one the door does not
	// serve, so a name cannot be probed.
	errCrewUnavailable = errors.New("crew not found")
	// errCheckFailed is a check the door could not make; it answers 503 and never admits.
	errCheckFailed = errors.New("could not check the crew")
)

// WithAccess sets who verifies callers and who decides what a verified caller may do.
// Without it every caller is anonymous and nothing is checked, as before identity existed.
func (h *Handler) WithAccess(auth *identity.Authenticator, authz identity.Authorizer) *Handler {
	h.auth, h.authz = auth, authz
	return h
}

// WithCrews gives the door the namespace's crews: a request must name a crew that exists and is
// served, and the crew's own restriction narrows who may ask it. restrictor applies that
// restriction. The binary always sets it; a handler built without one (a test) checks no crew.
func (h *Handler) WithCrews(dir CrewDirectory, restrictor identity.Restrictor) *Handler {
	h.crews, h.restrictor = dir, restrictor
	return h
}

// WithPersonSigner makes the door sign, for each question a person asks, the assertion the Moot's
// store checks before it gives an agent's runtime that person's scope. Without it a question
// carries none and the store gives its runtimes no person scope.
func (h *Handler) WithPersonSigner(s *identity.PersonSigner) *Handler {
	h.persons = s
	return h
}

// ExposeLabel makes the gateway stamp a Kubernetes caller's user name on the principal of the
// questions it queues, so a crew that chose to tell its agents who is asking can. It is never
// stored: the conversation's owner record holds the id alone.
func (h *Handler) ExposeLabel(on bool) *Handler {
	h.exposeLabel = on
	return h
}

// enforcing reports whether this gateway verifies callers.
func (h *Handler) enforcing() bool { return h.auth != nil && h.auth.Enforcing() }

// guard authenticates the caller of an API route, and for a Kubernetes caller checks they
// may use the crew, then hands the verified caller to next in the request's context. A
// gateway that enforces nothing passes every request through unchanged.
func (h *Handler) guard(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("crew") == identity.AnyCrew {
			httpError(w, http.StatusNotFound, errCrewUnavailable.Error())
			return
		}
		if !h.enforcing() {
			// A door that verifies no one still serves only crews that exist and are served, and
			// applies each crew's restriction to the anonymous caller, which no restriction admits.
			if err := h.mayAskCrew(r, identity.Caller{}); err != nil {
				h.refuseCrew(w, r, err)
				return
			}
			next(w, r)
			return
		}
		caller, err := h.auth.Authenticate(r)
		if err == nil {
			err = h.admits(r.Context(), r.PathValue("crew"), caller)
		}
		if err != nil {
			h.refuseCrew(w, r, err)
			return
		}
		next(w, r.WithContext(identity.WithCaller(r.Context(), caller)))
	}
}

// admits is the one rule for whether a verified caller may ask the named crew: a Kubernetes caller
// must be allowed to get that Crew, and the crew itself must exist, be served and admit the caller
// through its own restriction. A direct ask and a call another crew makes for a person both go through
// it, so there is one rule. A check that could not be made refuses, never admits.
func (h *Handler) admits(ctx context.Context, crew string, caller identity.Caller) error {
	if !caller.Anonymous() {
		if err := h.mayUseCrewNamed(ctx, crew, caller); err != nil {
			return err
		}
	}
	return h.mayAskCrewNamed(ctx, crew, caller)
}

// refuseCrew answers a refused request: 404 for a crew that is not served, else the refusal.
func (h *Handler) refuseCrew(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, errCrewUnavailable) {
		httpError(w, http.StatusNotFound, errCrewUnavailable.Error())
		return
	}
	if code, _ := identity.Status(err); code == http.StatusServiceUnavailable {
		handlerLog.Error(err, "Could not check the caller", "crew", r.PathValue("crew"))
	}
	refuse(w, err)
}

// mayAskCrew applies what the crew itself says, after the Moot's rule admitted the caller: the
// crew must exist and be served, and its restriction, when it declares one, must admit the caller
// as well. A restriction only narrows: it is asked after the Moot's rule and never instead of it,
// and an anonymous caller passes none. A crew that cannot be read refuses, never admits.
func (h *Handler) mayAskCrew(r *http.Request, caller identity.Caller) error {
	return h.mayAskCrewNamed(r.Context(), r.PathValue("crew"), caller)
}

// mayAskCrewNamed is mayAskCrew for the crew named name.
func (h *Handler) mayAskCrewNamed(ctx context.Context, name string, caller identity.Caller) error {
	if h.crews == nil || name == "" {
		return nil
	}
	crew, err := h.crews.Get(ctx, name)
	switch {
	case errors.Is(err, ErrCrewNotFound):
		return errCrewUnavailable
	case err != nil:
		handlerLog.Error(err, "Could not read the crew", "crew", name)
		return errCheckFailed
	case !crew.Enabled:
		return errCrewUnavailable
	}
	return h.restrictionAdmits(ctx, caller, crew)
}

// restrictionAdmits asks the crew's restriction about the caller.
func (h *Handler) restrictionAdmits(ctx context.Context, caller identity.Caller, crew Crew) error {
	if crew.Restrict.Empty() {
		return nil
	}
	if caller.Anonymous() {
		return identity.ErrForbidden
	}
	ok, err := h.restrictor.Permits(ctx, caller.Identity, crew.Restrict)
	switch {
	case err != nil:
		handlerLog.Error(err, "Could not check the crew's restriction", "crew", crew.Name)
		return errCheckFailed
	case !ok:
		return identity.ErrForbidden
	}
	return nil
}

// mayUseCrewNamed asks whether a verified caller may use the crew named name: get on that Crew. A review
// that could not be made refuses: it never allows.
func (h *Handler) mayUseCrewNamed(ctx context.Context, name string, caller identity.Caller) error {
	if h.authz == nil {
		return identity.ErrForbidden
	}
	allowed, err := h.authz.Allowed(ctx, caller.Identity, identity.UseAccess(h.namespace, name))
	if err != nil {
		return err
	}
	if !allowed {
		return identity.ErrForbidden
	}
	return nil
}

// refuse answers an authentication or authorization error. The cause of a failed check is
// logged by the caller, never sent.
func refuse(w http.ResponseWriter, err error) {
	code, message, challenge := identity.Refusal(err, "kubemoot-discussion-gateway")
	if challenge != "" {
		w.Header().Set("WWW-Authenticate", challenge)
	}
	httpError(w, code, message)
}

// callerOf is the caller the guard verified for r, or the anonymous caller.
func callerOf(r *http.Request) identity.Caller { return identity.CallerFrom(r.Context()) }

// turnDeadline is how long a turn may run, and so how long the assertion for it lasts: the same
// ceiling the turn's credential grant has, which the identity package's verifier cap equals.
const turnDeadline = grants.MaxLifetime

// assertionFor is the door's signed statement that p is the person the turn of conversationID is
// for: empty for a caller that is not a person (anonymous, or an id that cannot name a person
// scope), when the door signs none, or when signing fails, which leaves the turn without person
// memory rather than failing it.
func (h *Handler) assertionFor(p bus.Principal, conversationID string) string {
	if h.persons == nil || p.Kind == bus.PrincipalKindAnonymous || !operatorscope.ValidPersonID(p.ID) {
		return ""
	}
	token, err := h.persons.Assert(p.ID, conversationID, time.Now().Add(turnDeadline))
	if err != nil {
		handlerLog.Error(err, "Could not sign the person assertion; the turn has no person memory")
		return ""
	}
	return token
}

// askerOf is the principal of a question: the verified caller, and the trial the fitness runner
// tagged the question with, when the caller is the runner.
func (h *Handler) askerOf(r *http.Request, conversationID, trial string) *bus.Principal {
	p := h.principalOf(r, conversationID)
	if p != nil {
		p.Trial = h.trialFor(r, trial)
	}
	return p
}

// principalOf is the principal stamped on a request: the verified caller when this gateway
// verifies callers, and nothing otherwise, so an unconfigured crew's requests are
// unchanged. Any principal a client sent in the body is never read.
func (h *Handler) principalOf(r *http.Request, conversationID string) *bus.Principal {
	if !h.enforcing() {
		return nil
	}
	caller := callerOf(r)
	p := caller.Principal
	p.Assertion = h.assertionFor(p, conversationID)
	if h.exposeLabel && p.Kind == bus.PrincipalKindKubernetes && p.DisplayName == "" && caller.Identity != nil {
		p.DisplayName = identity.Label(caller.Identity.Subject)
	}
	return &p
}

// trialName is a CrewFitness name: a DNS subdomain.
var trialName = regexp.MustCompile(`^[a-z0-9]([-a-z0-9.]{0,251}[a-z0-9])?$`)

// trialFor is the fitness trial a question belongs to, "" for every question that does not. The tag
// is honored only on a request that carries the namespace's fitness runner's verified identity, so a
// crew's other callers (a person, a subscriber, any other workload, an anonymous caller) cannot
// move a turn's memory into a scope of their choosing: their tag is ignored and the question is
// asked as any other. A tag that is not a CrewFitness name is ignored the same way.
func (h *Handler) trialFor(r *http.Request, tag string) string {
	if tag == "" {
		return ""
	}
	if !h.enforcing() || !callerOf(r).Identity.IsFitnessRunner(h.namespace) || !trialName.MatchString(tag) {
		handlerLog.Info("Ignored a trial tag from a caller that is not the fitness runner", "crew", r.PathValue("crew"))
		return ""
	}
	return tag
}
