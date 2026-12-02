package api

import (
	"errors"
	"net/http"

	authorizationv1 "k8s.io/api/authorization/v1"

	"github.com/kubemoot/kubemoot/operator/pkg/identity"
)

// crewEntry is one crew the door lists: what a caller needs to choose who to ask.
type crewEntry struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Ready       bool   `json:"ready"`
	Phase       string `json:"phase,omitempty"`
}

// crewList is the answer to GET /api/v1/crews.
type crewList struct {
	Crews []crewEntry `json:"crews"`
}

// guardMoot authenticates the caller of a route that names no crew, and hands the verified caller
// to next. What the caller may see is decided inside, crew by crew. A gateway that enforces
// nothing passes every request through as the anonymous caller.
func (h *Handler) guardMoot(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !h.enforcing() {
			next(w, r)
			return
		}
		caller, err := h.auth.Authenticate(r)
		if err != nil {
			refuse(w, err)
			return
		}
		next(w, r.WithContext(identity.WithCaller(r.Context(), caller)))
	}
}

// listCrewsHandler answers GET /api/v1/crews with the crews of the namespace the caller may ask,
// each with its description and readiness: the caller chooses one and names it on every ask. A
// crew the caller may not ask is not listed, so the list shows no more than an ask would allow.
func (h *Handler) listCrewsHandler(w http.ResponseWriter, r *http.Request) {
	if h.crews == nil {
		httpError(w, http.StatusServiceUnavailable, "the door does not know its crews")
		return
	}
	crews, err := h.crews.List(r.Context())
	if err != nil {
		handlerLog.Error(err, "Could not list the crews")
		httpError(w, http.StatusServiceUnavailable, "could not read the crews")
		return
	}
	out := crewList{Crews: []crewEntry{}}
	for _, c := range crews {
		ok, err := h.mayListCrew(r, c)
		if err != nil {
			handlerLog.Error(err, "Could not check the caller for a crew", "crew", c.Name)
			httpError(w, http.StatusServiceUnavailable, "could not check the caller's access")
			return
		}
		if ok {
			out.Crews = append(out.Crews, crewEntry{Name: c.Name, Description: c.Description, Ready: c.Ready, Phase: c.Phase})
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// mayListCrew reports whether the caller may ask the crew: the same two rules guard applies, the
// Moot's and then the crew's own. A failed check is an error, never a yes.
func (h *Handler) mayListCrew(r *http.Request, c Crew) (bool, error) {
	if !c.Enabled {
		return false, nil
	}
	caller := callerOf(r)
	if h.enforcing() && !caller.Anonymous() {
		if h.authz == nil {
			return false, nil
		}
		allowed, err := h.authz.Allowed(r.Context(), caller.Identity, useCrew(h.namespace, c.Name))
		if err != nil || !allowed {
			return false, err
		}
	}
	err := h.restrictionAdmits(r.Context(), caller, c)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, identity.ErrForbidden):
		return false, nil
	}
	return false, err
}

// useCrew is the access of using a crew: get on the Crew itself.
func useCrew(namespace, crew string) authorizationv1.ResourceAttributes {
	return identity.UseAccess(namespace, crew)
}
