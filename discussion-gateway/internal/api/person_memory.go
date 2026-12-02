package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/kubemoot/kubemoot/operator/pkg/crewmemory"
	operatorscope "github.com/kubemoot/kubemoot/operator/pkg/crewscope"
	"github.com/nats-io/nats.go/jetstream"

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
// fact the crew kept about one person, by that person's key prefix, and nothing else. The
// person is the verified caller, who may always erase their own. With principal=<id> an
// operator who may delete the crew's conversations erases another person's, gives a reason in
// the Kubemoot-Access-Reason header, and is audited. The id in the query is only a name for
// the prefix to delete; it never grants anything, and a caller who is neither the person nor
// an operator is answered as for a person with no facts.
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
	js, ok := h.jetStreamFor(w)
	if !ok {
		return
	}
	report := removePersonFacts(r.Context(), js, operatorscope.Scope{Namespace: scope.Namespace, Crew: scope.Crew}, target)
	if report.Failed {
		writeJSON(w, http.StatusInternalServerError, report)
		return
	}
	handlerLog.Info("Erased the facts kept about a person", "crew", scope.Crew, "deleted", report.Deleted)
	writeJSON(w, http.StatusOK, report)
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

// removePersonFacts deletes every key under the person's prefix, then reads the prefix again:
// a key that is still there is a failure, never a success.
func removePersonFacts(
	ctx context.Context, js jetstream.JetStream, scope operatorscope.Scope, id string,
) personMemoryErasure {
	prefix := scope.PersonMemoryPrefix(id)
	if prefix == "" {
		return personMemoryErasure{Failed: true}
	}
	kv, err := js.KeyValue(ctx, crewmemory.BucketOf(scope.Crew))
	if errors.Is(err, jetstream.ErrBucketNotFound) {
		return personMemoryErasure{}
	}
	if err != nil {
		return personMemoryErasure{Failed: true}
	}
	deleted, err := deleteUnder(ctx, kv, prefix)
	if err != nil {
		handlerLog.Error(err, "Could not erase a person's facts", "crew", scope.Crew)
		return personMemoryErasure{Deleted: deleted, Failed: true}
	}
	if left, err := keysUnder(ctx, kv, prefix); err != nil || len(left) > 0 {
		return personMemoryErasure{Deleted: deleted, Failed: true}
	}
	return personMemoryErasure{Deleted: deleted}
}

// keysUnder lists the live keys that begin with prefix.
func keysUnder(ctx context.Context, kv jetstream.KeyValue, prefix string) ([]string, error) {
	lister, err := kv.ListKeysFiltered(ctx, prefix+">")
	if err != nil {
		return nil, err
	}
	var keys []string
	for key := range lister.Keys() {
		keys = append(keys, key)
	}
	return keys, nil
}

// deleteUnder purges every key that begins with prefix and returns how many it purged.
func deleteUnder(ctx context.Context, kv jetstream.KeyValue, prefix string) (int, error) {
	keys, err := keysUnder(ctx, kv, prefix)
	if err != nil {
		return 0, err
	}
	deleted := 0
	var failed error
	for _, key := range keys {
		if err := kv.Purge(ctx, key); err != nil {
			failed = err
			continue
		}
		deleted++
	}
	return deleted, failed
}
