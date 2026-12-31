package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/kubemoot/kubemoot/discussion-gateway/internal/crewscope"
	"github.com/kubemoot/kubemoot/discussion-gateway/internal/grants"
	natsclient "github.com/kubemoot/kubemoot/discussion-gateway/internal/nats"
	"github.com/kubemoot/kubemoot/operator/pkg/askerzone"
	"github.com/kubemoot/kubemoot/operator/pkg/bus"
	opscope "github.com/kubemoot/kubemoot/operator/pkg/crewscope"
	"github.com/kubemoot/kubemoot/operator/pkg/httporigin"
	"github.com/kubemoot/kubemoot/operator/pkg/identity"
	"github.com/nats-io/nats.go/jetstream"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
)

const (
	headerContentType    = "Content-Type"
	mimeJSON             = "application/json"
	errNATSNotConfigured = "NATS not configured"
	agentNameGateway     = "discussion-gateway"
	// errorChannel is the channel token of the synthetic error thread.
	errorChannel = "broadcast"
	// JSON response keys and readiness statuses; keyError is also the log key.
	keyError       = "error"
	keyStatus      = "status"
	keyMessageType = "messageType"
	statusNotReady = "not ready"
	statusReady    = "ready"
)

var handlerLog = logf.Log.WithName("api-handler")

// Handler serves the Discussion API endpoints for crews in one namespace.
type Handler struct {
	natsClient *natsclient.Client
	requests   *requestLog
	namespace  string
	// streamsEnd ends every open stream when it is done, such as at shutdown.
	streamsEnd context.Context
	// allowedOrigins are the browser origins the stream's CORS headers admit; empty sends none.
	allowedOrigins map[string]struct{}
	// auth and authz verify callers; nil means every caller is anonymous and nothing is checked.
	auth  *identity.Authenticator
	authz identity.Authorizer
	// crews and restrictor make the door a Moot's: see WithCrews. Nil crews checks no crew.
	crews      CrewDirectory
	restrictor identity.Restrictor
	// exposeLabel stamps a Kubernetes caller's user name on the queued principal, for a crew that
	// tells its agents who is asking.
	exposeLabel bool
	// persons signs the assertion of who a turn is for; nil signs none.
	persons *identity.PersonSigner
	// memory is the Moot store, where every crew's, the Moot's and each person's facts live; nil when the
	// install runs no store, which leaves memory views empty and memory erasure unavailable.
	memory MemoryStore
	// grants holds the tokens of callers whose verifier passes them to tools; nil keeps none.
	grants      grants.Store
	passIssuers map[string]struct{}
	// now is the clock the grants' expiry is computed on; nil means time.Now.
	now func() time.Time
	// peers answers calls between crews; nil refuses them. See WithPeers.
	peers *peerSupport
	// recruitments are the requests for help the door lets a person decide; nil answers 503. See WithRecruitments.
	recruitments RecruitmentStore
	// recordWaitFor overrides the safety net of the wait for a request's record; a test sets it. Zero keeps it.
	recordWaitFor time.Duration
	// deprecatedRoute logs the first call of a deprecated route once.
	deprecatedRoute sync.Once
}

// NewHandler creates a new API handler whose NATS subjects are scoped to namespace.
func NewHandler(natsClient *natsclient.Client, namespace string) *Handler {
	return &Handler{
		natsClient: natsClient,
		requests:   newRequestLog(time.Hour),
		namespace:  namespace,
		streamsEnd: context.Background(),
	}
}

// AllowOrigins sets the browser origins whose pages may read a stream, replacing any set
// before. Only valid exact origins are kept (see httporigin.Valid). With none set the
// gateway sends no CORS headers.
func (h *Handler) AllowOrigins(origins []string) *Handler {
	h.allowedOrigins = make(map[string]struct{}, len(origins))
	for _, origin := range origins {
		if httporigin.Valid(origin) {
			h.allowedOrigins[origin] = struct{}{}
		}
	}
	return h
}

// EndStreamsOn makes every open stream end when ctx is done. Other requests are not
// affected, so a question posted during a shutdown is still queued.
func (h *Handler) EndStreamsOn(ctx context.Context) *Handler {
	h.streamsEnd = ctx
	return h
}

// scopeFor returns the crew's scope in this gateway's namespace, writing a 400
// and returning false when the crew name is not a valid subject token.
func (h *Handler) scopeFor(w http.ResponseWriter, crew string) (crewscope.Scope, bool) {
	scope, err := crewscope.New(h.namespace, crew)
	if err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return crewscope.Scope{}, false
	}
	return scope, true
}

// RegisterRoutes registers all API routes on the given mux.
func (h *Handler) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /health", h.healthHandler)
	mux.HandleFunc("GET /ready", h.readyHandler)
	mux.HandleFunc("POST /api/v1/discussions/{crew}", h.guard(h.postDiscussion))
	mux.HandleFunc("POST /api/v1/peers/ask", h.peerAsk)
	mux.HandleFunc("GET /api/v1/crews", h.guardMoot(h.listCrewsHandler))
	mux.HandleFunc("POST /api/v1/recruitments/request", h.requestHelp)
	mux.HandleFunc("GET /api/v1/recruitments", h.guardMoot(h.listRecruitments))
	mux.HandleFunc("POST /api/v1/recruitments/{id}/decision", h.guardMoot(h.decideRecruitment))
	mux.HandleFunc("GET /api/v1/conversations", h.guardMoot(h.listMootConversationsHandler))
	mux.HandleFunc("GET /api/v1/discussions/{crew}", h.guard(h.listConversationsHandler))
	mux.HandleFunc("GET /api/v1/discussions/{crew}/events", h.guard(h.streamConversationEvents))
	mux.HandleFunc("GET /api/v1/discussions/{crew}/workspace", h.guard(h.getWorkspace))
	mux.HandleFunc("GET /api/v1/discussions/{crew}/artifact", h.guard(h.getArtifactDeprecated))
	mux.HandleFunc("POST /api/v1/discussions/{crew}/{conversationId}/stop", h.guard(h.stopHandler))
	mux.HandleFunc("POST /api/v1/discussions/{crew}/{conversationId}/pause", h.guard(h.controlHandler(pauseControl)))
	mux.HandleFunc("POST /api/v1/discussions/{crew}/{conversationId}/resume", h.guard(h.controlHandler(resumeControl)))
	mux.HandleFunc("GET /api/v1/discussions/{crew}/memory", h.guard(h.getCrewMemory))
	mux.HandleFunc("GET /api/v1/discussions/{crew}/fitness-artifact", h.guard(h.getFitnessArtifact))
	mux.HandleFunc("GET /api/v1/memory/person/export", h.guardMoot(h.exportPersonMemory))
	mux.HandleFunc("DELETE /api/v1/discussions/{crew}/memory/person", h.guard(h.erasePersonMemory))
	mux.HandleFunc("DELETE /api/v1/discussions/{crew}/{conversationId}", h.guard(h.deleteConversation))
	mux.HandleFunc("PUT /api/v1/discussions/{crew}/{conversationId}/credential", h.guard(h.renewCredential))
	mux.HandleFunc("GET /api/v1/discussions/{crew}/{conversationId}/stream", h.guard(h.streamDiscussion))
	mux.HandleFunc("GET /api/v1/discussions/{crew}/{conversationId}/state", h.guard(h.conversationState))
}

func (h *Handler) healthHandler(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{keyStatus: "ok"})
}

// readyHandler is the readiness probe: ready only while connected to NATS, so the
// Service sends questions and streams only to a gateway that can serve them.
func (h *Handler) readyHandler(w http.ResponseWriter, r *http.Request) {
	switch {
	case !h.natsClient.IsConfigured():
		writeJSON(w, http.StatusServiceUnavailable,
			map[string]string{keyStatus: statusNotReady, metaReason: errNATSNotConfigured})
	case !h.natsClient.Connected():
		writeJSON(w, http.StatusServiceUnavailable,
			map[string]string{keyStatus: statusNotReady, "reason": "not connected to NATS"})
	default:
		writeJSON(w, http.StatusOK, map[string]string{keyStatus: statusReady})
	}
}

const (
	maxLocalDateTimeLength = 32
	localDateTimeLayout    = "2006-01-02T15:04:05"
)

var (
	// localDateTimeShape is an ISO local date-time with a four-digit year and no offset.
	localDateTimeShape = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}(:\d{2}(\.\d{1,9})?)?$`)
)

const errInvalidConversationID = opscope.ErrInvalidConversationID

// validConversationID reports whether id is 1 to 128 letters, digits, '-' or '_'.
func validConversationID(id string) bool {
	return opscope.ValidConversationID(id)
}

// askerZone returns the asker's zone when it names a zone of the IANA database. Any other value is
// dropped, with a debug line that does not repeat it: a bad zone behaves like none, and the crew
// falls back to its default zone.
func askerZone(timeZone string) string {
	if timeZone == "" {
		return ""
	}
	zone, ok := askerzone.Valid(timeZone)
	if !ok {
		handlerLog.V(1).Info("Dropped a time zone that is not in the IANA database")
	}
	return zone
}

// validateLocalDateTime returns why the requester's local date-time is unusable, or "" when it is
// absent or well formed.
func validateLocalDateTime(localDateTime string) string {
	if localDateTime == "" {
		return ""
	}
	if len(localDateTime) > maxLocalDateTimeLength || !localDateTimeShape.MatchString(localDateTime) {
		return "invalid localDateTime"
	}
	// The layout accepts a missing seconds part and fractional seconds as given.
	if _, err := time.Parse(localDateTimeLayout, padSeconds(localDateTime)); err != nil {
		return "invalid localDateTime"
	}
	return ""
}

// padSeconds adds ":00" to a date-time that omits seconds, so one layout parses every accepted shape.
func padSeconds(localDateTime string) string {
	if len(localDateTime) == len("2006-01-02T15:04") {
		return localDateTime + ":00"
	}
	return localDateTime
}

// invalidAsk returns why a question cannot be queued, or "" when it can.
func invalidAsk(req bus.PostDiscussionRequest) string {
	switch {
	case strings.TrimSpace(req.Message) == "":
		return "message is required"
	case validateLocalDateTime(req.LocalDateTime) != "":
		return validateLocalDateTime(req.LocalDateTime)
	case req.ConversationID != "" && !validConversationID(req.ConversationID):
		return errInvalidConversationID
	}
	return ""
}

func (h *Handler) postDiscussion(w http.ResponseWriter, r *http.Request) {
	scope, ok := h.scopeFor(w, r.PathValue("crew"))
	if !ok {
		return
	}

	var req bus.PostDiscussionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httpError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if msg := invalidAsk(req); msg != "" {
		httpError(w, http.StatusBadRequest, msg)
		return
	}

	if !h.natsClient.IsConfigured() {
		httpError(w, http.StatusServiceUnavailable, errNATSNotConfigured)
		return
	}

	// Use provided conversationId or generate one
	conversationID := req.ConversationID
	if conversationID == "" {
		conversationID = uuid.New().String()
	}

	if !h.mayAsk(w, r, scope, conversationID) {
		return
	}

	if !h.holdForAsk(w, r, conversationID) {
		return
	}
	h.rememberAsker(r, scope, conversationID, req.Incognito)
	h.queueDiscussion(w, r, scope, req, conversationID)
}

// queueDiscussion publishes the question to the request stream and answers the caller. A
// question that could not be queued drops the token kept for it.
func (h *Handler) queueDiscussion(
	w http.ResponseWriter, r *http.Request, scope crewscope.Scope, req bus.PostDiscussionRequest, conversationID string,
) {
	crew := scope.Crew
	// Publish to KUBEMOOT_REQUEST stream; the coordinator pulls and processes FIFO
	subject := scope.RequestSubject()
	requestID := uuid.NewString()
	reqBody, _ := json.Marshal(bus.DiscussionRequest{
		RequestID:      requestID,
		Message:        req.Message,
		ConversationID: conversationID,
		Namespace:      scope.Namespace,
		Crew:           crew,
		Timestamp:      time.Now().UTC().Format(time.RFC3339),
		UseRag:         true,
		UseTools:       true,
		TimeZone:       askerZone(req.TimeZone),
		LocalDateTime:  req.LocalDateTime,
		Principal:      h.askerOf(r, conversationID, req.Trial),
		Incognito:      req.Incognito,
	})

	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	if err := h.natsClient.Publish(ctx, subject, reqBody); err != nil {
		handlerLog.Error(err, "Failed to queue request to NATS", "crew", crew, "subject", subject)
		h.dropCredential(conversationID)
		h.publishCoordinatorError(scope, conversationID, fmt.Sprintf("failed to queue request: %v", err))
		httpError(w, http.StatusServiceUnavailable, "failed to queue discussion request")
		return
	}

	requestedAt := h.requests.record(conversationID)
	h.requests.identify(conversationID, requestID, requestedAt)
	handlerLog.Info("Queued discussion request",
		"crew", crew, "conversationId", conversationID, "requestId", requestID, "subject", subject)

	// Return immediately; the client opens the SSE stream to follow progress.
	writeJSON(w, http.StatusOK, bus.PostDiscussionResponse{
		ConversationID: conversationID,
		RequestedAt:    requestedAt.UTC().Format(time.RFC3339Nano),
		RequestID:      requestID,
	})
}

func (h *Handler) streamDiscussion(w http.ResponseWriter, r *http.Request) {
	conversationID := r.PathValue("conversationId")
	if conversationID == "" {
		httpError(w, http.StatusBadRequest, "conversationId is required")
		return
	}
	if !validConversationID(conversationID) {
		httpError(w, http.StatusBadRequest, errInvalidConversationID)
		return
	}
	scope, ok := h.scopeFor(w, r.PathValue("crew"))
	if !ok {
		return
	}
	if !h.mayRead(w, r, scope, conversationID, opStream) {
		return
	}
	req, js, ok := h.streamedTurn(w, r, scope, conversationID)
	if !ok {
		return
	}

	emit, ok := h.sseEmitter(w, r)
	if !ok {
		return
	}
	emit = h.endGrantOnDone(conversationID, callerOf(r).Principal, emit)

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	defer context.AfterFunc(h.streamsEnd, cancel)()

	// Stream blocks until thread_close, the NATS subscription ends, the client leaves,
	// or the gateway shuts down.
	if err := streamDiscussion(ctx, js, scope, req, emit); err != nil && !errors.Is(err, context.Canceled) {
		handlerLog.Info("Stream ended before the thread closed",
			"crew", scope.Crew, "conversationId", conversationID, keyError, err.Error())
	}
}

// streamedTurn is the turn a stream follows and the JetStream it reads, or false after answering
// why there is none.
func (h *Handler) streamedTurn(
	w http.ResponseWriter, r *http.Request, scope crewscope.Scope, conversationID string,
) (streamRequest, jetstream.JetStream, bool) {
	req, err := h.parseStreamRequest(r, conversationID)
	if err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return req, nil, false
	}
	js, ok := h.jetStreamFor(w)
	if !ok {
		return req, nil, false
	}
	req, err = ownResume(r.Context(), js, scope, req)
	if err != nil {
		handlerLog.Error(err, "Could not check the thread a stream resumes", "crew", scope.Crew)
		httpError(w, http.StatusServiceUnavailable, errReadStream)
		return req, nil, false
	}
	return req, js, true
}

// sseHeaders sets the SSE response headers and returns the flusher, or false after
// answering 500 when w cannot stream.
func (h *Handler) sseHeaders(w http.ResponseWriter, r *http.Request) (http.Flusher, bool) {
	w.Header().Set(headerContentType, "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no") // nginx buffering off

	h.writeCORS(w, r)

	flusher, ok := w.(http.Flusher)
	if !ok {
		httpError(w, http.StatusInternalServerError, "streaming not supported")
		return nil, false
	}
	return flusher, true
}

// sseEmitter sets the SSE response headers and returns a function that writes and
// flushes one event, or false after answering 500 when w cannot stream.
func (h *Handler) sseEmitter(w http.ResponseWriter, r *http.Request) (func(SSEEvent), bool) {
	flusher, ok := h.sseHeaders(w, r)
	if !ok {
		return nil, false
	}
	return func(event SSEEvent) {
		if writeSSE(w, event) == nil {
			flusher.Flush()
		}
	}, true
}

// writeCORS lets a browser page read the stream only when its Origin is on the allow-list,
// answering with that exact origin. Credentials are never allowed. With an empty list no
// CORS header is sent, so browsers keep their same-origin rule.
func (h *Handler) writeCORS(w http.ResponseWriter, r *http.Request) {
	if len(h.allowedOrigins) == 0 {
		return
	}
	w.Header().Add("Vary", "Origin")
	origin := r.Header.Get("Origin")
	if _, ok := h.allowedOrigins[origin]; ok {
		w.Header().Set("Access-Control-Allow-Origin", origin)
	}
}

// writeSSE writes one event, with its id field when it has one.
func writeSSE(w io.Writer, event SSEEvent) error {
	return writeSSEData(w, event.ID, event)
}

// writeSSEData writes v as one event's data, with an id field when id is not empty.
func writeSSEData(w io.Writer, id string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if id != "" {
		if _, err := fmt.Fprintf(w, "id: %s\n", id); err != nil {
			return err
		}
	}
	_, err = fmt.Fprintf(w, "data: %s\n\n", data)
	return err
}

// parseStreamRequest reads which turn a stream follows. The resume point is the
// standard Last-Event-ID header, or the lastEventId query parameter for clients that
// cannot set headers. The turn is named by the requestId the POST returned; see
// identifyTurn for a client that sends only since, or neither.
func (h *Handler) parseStreamRequest(r *http.Request, conversationID string) (streamRequest, error) {
	req := streamRequest{conversationID: conversationID, requestID: r.URL.Query().Get("requestId")}
	lastEventID := r.Header.Get("Last-Event-ID")
	if lastEventID == "" {
		lastEventID = r.URL.Query().Get("lastEventId")
	}
	resume, err := parseResumePoint(lastEventID)
	if err != nil {
		return req, err
	}
	req.resume = resume
	since := r.URL.Query().Get("since")
	if since == "" {
		h.identifyLatestTurn(&req)
		return req, nil
	}
	t, err := time.Parse(time.RFC3339Nano, since)
	if err != nil {
		return req, fmt.Errorf("since %q is not an RFC 3339 time", since)
	}
	h.identifyTurn(&req, t)
	return req, nil
}

// identifyTurn sets the turn of a stream that names when its request was queued: without a
// requestId, the request this gateway queued at exactly that time names it.
func (h *Handler) identifyTurn(req *streamRequest, since time.Time) {
	req.notBefore = since.Add(-clockSkew)
	if req.requestID != "" {
		return
	}
	if q, ok := h.requests.find(req.conversationID, func(q loggedRequest) bool { return q.at.Equal(since) }); ok {
		req.requestID = q.id
	}
}

// identifyLatestTurn sets the turn of a stream that names no time: the request its requestId
// names, else the latest this gateway queued for the conversation. A requestId this gateway
// did not queue has an unknown time, so the stream reads as far back as it may, and takes a
// thread without an ID only from the short look-back of a new stream.
func (h *Handler) identifyLatestTurn(req *streamRequest) {
	q, ok := h.requests.find(req.conversationID, func(q loggedRequest) bool {
		return req.requestID == "" || q.id == req.requestID
	})
	switch {
	case ok:
		req.requestID, req.notBefore = q.id, q.at.Add(-clockSkew)
	case req.requestID != "":
		req.untimed, req.notBefore = true, time.Now().Add(-startTimeOffset)
	default:
		req.notBefore = h.requests.notBefore(req.conversationID)
	}
}

// publishCoordinatorError publishes synthetic thread_start + thread_close messages
// to NATS so the SSE stream terminates immediately with an error instead of hanging.
// Best-effort: logs errors but does not propagate them.
func (h *Handler) publishCoordinatorError(scope crewscope.Scope, conversationID, errMsg string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	threadID := "gateway-error-" + uuid.New().String()[:8]
	subject := scope.DiscussSubject(errorChannel, threadID)

	// thread_start lets the SSE consumer find the thread by conversationId, the
	// synthesis carries the error, and thread_close ends the stream.
	messages := []bus.DiscussionMessage{
		{MessageType: msgThreadStart, Metadata: bus.DiscussionMessageMetadata{metaConversationID: conversationID}},
		{MessageType: msgSynthesis,
			Content: fmt.Sprintf("The discussion could not be started: %s. Please try again.", errMsg)},
		{MessageType: msgThreadClose},
	}
	for _, m := range messages {
		m.MessageID, m.ThreadID, m.AgentName = uuid.New().String(), threadID, agentNameGateway
		data, err := json.Marshal(m)
		if err == nil {
			err = h.natsClient.Publish(ctx, subject, data)
		}
		if err != nil {
			handlerLog.Info("Failed to publish the coordinator error", keyMessageType, m.MessageType, keyError, err.Error())
			return
		}
	}

	handlerLog.Info("Published coordinator error to NATS",
		"namespace", scope.Namespace, "crew", scope.Crew, "conversationId", conversationID,
		"threadId", threadID, keyError, errMsg)
}

func httpError(w http.ResponseWriter, code int, message string) {
	writeJSON(w, code, bus.ErrorResponse{Error: message})
}

// writeJSON writes v as the JSON response with the status code. An encoding failure
// means the client went away; there is no one left to tell.
func writeJSON(w http.ResponseWriter, code int, v interface{}) {
	w.Header().Set(headerContentType, mimeJSON)
	w.WriteHeader(code)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		handlerLog.V(1).Info("Could not write the response", keyError, err.Error())
	}
}
