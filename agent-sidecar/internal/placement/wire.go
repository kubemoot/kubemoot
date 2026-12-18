package placement

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
)

// The routes of the placement API, under apiRoot, as the service serves them. The contract file
// placement-core/contract/placement-v1.openapi.json lists the same routes; the client's tests fail when
// the client calls one the contract lacks.
const (
	apiRoot       = "/placement/v1"
	routePlace    = apiRoot + "/place"
	routeRelease  = apiRoot + "/release"
	routeOutcomes = apiRoot + "/outcomes"
	routeWaits    = apiRoot + "/waits"
	routeCapacity = apiRoot + "/capacity"
	routeAwait    = apiRoot + "/capacity/await"
	// routePlan is the plan of one thread; the thread id is escaped into the path.
	routePlan = apiRoot + "/threads/%s/plan"
)

// ErrCall is a placement route that answered a status the client cannot use. The caller logs it with
// the route and the status.
type ErrCall struct {
	Method string
	Route  string
	Status int
	Body   string
}

func (e *ErrCall) Error() string {
	return fmt.Sprintf("%s %s answered %d: %s", e.Method, e.Route, e.Status, e.Body)
}

// wireModel is one acceptable model as the service reads it. The sidecar names the model only: the
// service resolves the footprint from its servers' state and the KV need from the request's prompt and
// output token counts, so the sidecar holds no copy of that computation.
type wireModel struct {
	Name string `json:"name"`
}

func wireModels(names []string) []wireModel {
	out := make([]wireModel, 0, len(names))
	for _, n := range names {
		out = append(out, wireModel{Name: n})
	}
	return out
}

// placeBody is the body of POST /place, the fields the service reads.
type placeBody struct {
	Namespace       string      `json:"namespace,omitempty"`
	Crew            string      `json:"crew"`
	Agent           string      `json:"agent"`
	ThreadID        string      `json:"threadId,omitempty"`
	Phase           string      `json:"phase,omitempty"`
	Models          []wireModel `json:"models"`
	PromptTokens    int64       `json:"promptTokens,omitempty"`
	PromptChars     int64       `json:"promptChars,omitempty"`
	MaxOutputTokens int64       `json:"maxOutputTokens,omitempty"`
	MayUnload       bool        `json:"mayUnload"`
}

func (r Request) wire() placeBody {
	return placeBody{Namespace: r.Namespace, Crew: r.Crew, Agent: r.Agent, ThreadID: r.ThreadID, Phase: r.Phase,
		Models: wireModels(r.Models), PromptTokens: r.PromptTokens, PromptChars: r.PromptChars,
		MaxOutputTokens: r.MaxOutputTokens, MayUnload: r.MayUnload}
}

// planBody is the body of POST /threads/{id}/plan; the thread is in the path.
type planBody struct {
	Namespace string      `json:"namespace,omitempty"`
	Crew      string      `json:"crew"`
	Agent     string      `json:"agent"`
	Phase     string      `json:"phase,omitempty"`
	Models    []wireModel `json:"models"`
	MayUnload bool        `json:"mayUnload"`
}

func (r PlanRequest) wire() planBody {
	return planBody{Namespace: r.Namespace, Crew: r.Crew, Agent: r.Agent, Phase: r.Phase,
		Models: wireModels(r.Models), MayUnload: r.MayUnload}
}

// waitBody is the body of POST /waits: a call of this agent waits for the model, or no longer does.
type waitBody struct {
	Namespace string `json:"namespace,omitempty"`
	Crew      string `json:"crew"`
	Agent     string `json:"agent"`
	Model     string `json:"model"`
	Active    bool   `json:"active"`
}

// placeReply is the 200 body of POST /place.
type placeReply struct {
	Server   string   `json:"server"`
	Endpoint string   `json:"endpoint"`
	Model    string   `json:"model"`
	Queued   bool     `json:"queued"`
	ColdLoad bool     `json:"coldLoad"`
	Evicted  []string `json:"evicted"`
	Ticket   struct {
		ID string `json:"ticketId"`
	} `json:"ticket"`
	Decision struct {
		Reason string `json:"reason"`
	} `json:"decision"`
}

func decodeReply(body []byte) (Reply, error) {
	var w placeReply
	if err := json.Unmarshal(body, &w); err != nil {
		return Reply{}, err
	}
	if w.Evicted == nil {
		w.Evicted = []string{}
	}
	return Reply{Server: w.Server, Endpoint: w.Endpoint, Model: w.Model, Reason: w.Decision.Reason, Ticket: w.Ticket.ID,
		Queued: w.Queued, ColdLoad: w.ColdLoad, Evicted: w.Evicted}, nil
}

// capacityBody is the body of GET /capacity and of the answer to POST /capacity/await.
type capacityBody struct {
	Version int64 `json:"version"`
}

// awaitBody asks to stay open until the capacity counter differs from Seen.
type awaitBody struct {
	Seen int64 `json:"seen"`
}

func callError(method, route string, status int, body []byte) *ErrCall {
	return &ErrCall{Method: method, Route: route, Status: status, Body: string(bytes.TrimSpace(body))}
}

// isSuccess reports whether status is a success answer.
func isSuccess(status int) bool {
	return status >= http.StatusOK && status < http.StatusMultipleChoices
}
