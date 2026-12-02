package api

import (
	"context"
	"net/http"

	operatorscope "github.com/kubemoot/kubemoot/operator/pkg/crewscope"

	"github.com/kubemoot/kubemoot/discussion-gateway/internal/crewscope"
)

// opErasePerson names the audit record of an operator erasing one person's memory.
const opErasePerson = "erase-person-memory"

const (
	errNoPersonMemory = "this crew does not verify callers, so it keeps no facts about people"
	errNotAPerson     = "the caller is not a person this crew has verified"
	errBadPrincipal   = "principal is not a principal id"
)

// personMemoryErasure is what a request to erase one person's memory removed.
type personMemoryErasure struct {
	// Deleted is how many of the person's facts were removed.
	Deleted int `json:"deleted"`
	// Failed is set when facts could not be removed or some remain; repeat the request.
	Failed bool `json:"failed,omitempty"`
}

// erasePersonMemory answers DELETE /api/v1/discussions/{crew}/memory/person: it removes every
// fact kept about one person, by the prefix of that person's scope in the Moot store. A person's
// scope belongs to the Moot, not to a crew, so this erases the person's facts for every crew of the
// Moot, and the crew in the path only says which door the request came through. The person is the
// verified caller, who may always erase their own. With principal=<id> an operator who may delete
// the crew's conversations erases another person's, gives a reason in the Kubemoot-Access-Reason
// header, and is audited. The id in the query is only a name for the scope to erase; it never grants
// anything, and a caller who is neither the person nor an operator is answered as for a person with
// no facts.
func (h *Handler) erasePersonMemory(w http.ResponseWriter, r *http.Request) {
	scope, ok := h.scopeFor(w, r.PathValue("crew"))
	if !ok {
		return
	}
	if !h.enforcing() {
		httpError(w, http.StatusNotFound, errNoPersonMemory)
		return
	}
	target, ok := h.personToErase(w, r, scope)
	if !ok {
		return
	}
	store := h.storeOrRefuse(w)
	if store == nil {
		return
	}
	erased, err := store.EraseScope(r.Context(), scopePerson, target)
	if err != nil {
		handlerLog.Error(err, "Could not erase a person's facts", "crew", scope.Crew)
		writeJSON(w, http.StatusInternalServerError, personMemoryErasure{Failed: true})
		return
	}
	handlerLog.Info("Erased the facts kept about a person", "crew", scope.Crew, "deleted", erased.Facts)
	writeJSON(w, http.StatusOK, personMemoryErasure{Deleted: erased.Facts})
}

// exportPersonMemory answers GET /api/v1/memory/person/export with the verified caller's own
// person-scope facts from the Moot store, for every crew of the Moot. Only the door may export a
// person's scope, because only the door has authenticated the person. The person is always the
// verified caller: nothing in the request names one.
func (h *Handler) exportPersonMemory(w http.ResponseWriter, r *http.Request) {
	person := h.memoryPerson(r)
	if person == "" {
		httpError(w, http.StatusForbidden, errNotAPerson)
		return
	}
	store := h.storeOrRefuse(w)
	if store == nil {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), memoryReadTimeout)
	defer cancel()
	facts, err := store.Export(ctx, scopePerson, person)
	if err != nil {
		handlerLog.Error(err, "Could not export a person's facts")
		httpError(w, http.StatusServiceUnavailable, "could not read the memory")
		return
	}
	out := crewMemoryList{Facts: make([]crewMemoryFact, 0, len(facts))}
	for _, f := range facts {
		out.Facts = append(out.Facts, memoryFactOf(h.namespace, scopePerson, person, f))
	}
	writeJSON(w, http.StatusOK, out)
}

// personToErase is the person whose facts the request erases, and false after answering a refusal.
func (h *Handler) personToErase(w http.ResponseWriter, r *http.Request, scope crewscope.Scope) (string, bool) {
	caller := callerOf(r)
	asked := r.URL.Query().Get("principal")
	own := caller.Principal.ID
	if asked == "" || asked == own {
		if caller.Anonymous() || !operatorscope.ValidPersonID(own) {
			httpError(w, http.StatusNotFound, errNotAPerson)
			return "", false
		}
		return own, true
	}
	if !operatorscope.ValidPersonID(asked) {
		httpError(w, http.StatusBadRequest, errBadPrincipal)
		return "", false
	}
	if !h.operatorAccess(w, r, scope, verbDelete, opErasePerson, "", asked) {
		return "", false
	}
	return asked, true
}
