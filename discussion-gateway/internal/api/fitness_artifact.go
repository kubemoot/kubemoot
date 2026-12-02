package api

import (
	"errors"
	"io"
	"net/http"
	"path"
	"strconv"
	"strings"

	"github.com/nats-io/nats.go/jetstream"

	"github.com/kubemoot/kubemoot/discussion-gateway/internal/crewscope"
)

// maxFitnessKeyLength bounds an object key the route accepts.
const maxFitnessKeyLength = 512

// errFitnessArtifactGone is the one answer for an object that is not there, a key outside the
// namespace, and a key that is not a key.
var errFitnessArtifactGone = errors.New("fitness artifact not found; fitness artifacts expire with their retention")

// fitnessKeyInScope reports whether key can name an object of a fitness run in the namespace: it starts
// with <namespace>/ and holds no empty, relative or backslash segment.
func fitnessKeyInScope(scope crewscope.Scope, key string) bool {
	rest, ok := strings.CutPrefix(key, scope.Namespace+"/")
	if !ok || rest == "" || len(key) > maxFitnessKeyLength || strings.ContainsAny(key, "\\\x00") {
		return false
	}
	for _, segment := range strings.Split(rest, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return false
		}
	}
	return true
}

// getFitnessArtifact answers GET /api/v1/discussions/{crew}/fitness-artifact?key=<object key> with
// an object of the crew's fitness artifacts bucket (a run's transcript or a report), read with the
// gateway's own credential: the dashboard holds none. The bucket is the crew's own, so a key that
// names another crew's object finds nothing; a key outside the namespace is answered as not found,
// the same as a missing one.
func (h *Handler) getFitnessArtifact(w http.ResponseWriter, r *http.Request) {
	scope, ok := h.scopeFor(w, r.PathValue("crew"))
	if !ok {
		return
	}
	key := r.URL.Query().Get("key")
	if key == "" {
		httpError(w, http.StatusBadRequest, "key is required")
		return
	}
	if !fitnessKeyInScope(scope, key) {
		httpError(w, http.StatusNotFound, errFitnessArtifactGone.Error())
		return
	}
	js, ok := h.jetStreamFor(w)
	if !ok {
		return
	}
	obj, err := openFrom(r.Context(), js, scope.FitnessBucket(), key)
	if errors.Is(err, errArtifactGone) {
		httpError(w, http.StatusNotFound, errFitnessArtifactGone.Error())
		return
	}
	if err != nil {
		handlerLog.Error(err, "Failed to read a fitness artifact", "crew", scope.Crew, "key", key)
		httpError(w, http.StatusServiceUnavailable, "could not read the fitness artifact store")
		return
	}
	defer func() { _ = obj.Close() }()
	writeFitnessArtifact(w, obj, key)
}

// writeFitnessArtifact streams the object with a content type its key's extension names.
func writeFitnessArtifact(w http.ResponseWriter, obj jetstream.ObjectResult, key string) {
	w.Header().Set(headerContentType, fitnessContentType(key))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if info, err := obj.Info(); err == nil {
		w.Header().Set("Content-Length", strconv.FormatUint(info.Size, 10))
	}
	w.WriteHeader(http.StatusOK)
	if _, err := io.Copy(w, obj); err != nil {
		handlerLog.V(1).Info("Could not send the fitness artifact", keyError, err.Error())
	}
}

func fitnessContentType(key string) string {
	switch strings.ToLower(path.Ext(key)) {
	case ".json":
		return mimeJSON
	case ".xlsx":
		return "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	}
	return "text/plain; charset=utf-8"
}
