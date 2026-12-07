package api

import "time"

// The wire types. They are plain JSON with camelCase names and RFC 3339 times,
// and they are not the store's own types: the contract can change shape
// without changing the API, and the API never exposes a backend.

// scopeJSON names a scope. A trial scope's ref is the CrewFitness name and its crew is the crew that owns
// the trial: an agent runtime may leave crew out (the store takes its own), and naming another crew's is refused.
type scopeJSON struct {
	Scope string `json:"scope"`
	Ref   string `json:"ref,omitempty"`
	Crew  string `json:"crew,omitempty"`
}

type sourceJSON struct {
	ConversationID string `json:"conversationId,omitempty"`
	Principal      string `json:"principal,omitempty"`
}

type factJSON struct {
	ID         string            `json:"id"`
	Text       string            `json:"text"`
	Attributes map[string]string `json:"attributes,omitempty"`
	Vector     []float32         `json:"vector,omitempty"`
	Source     sourceJSON        `json:"source"`
}

type storedFactJSON struct {
	ID         string            `json:"id"`
	Text       string            `json:"text"`
	Attributes map[string]string `json:"attributes,omitempty"`
	Scope      string            `json:"scope"`
	CreatedAt  time.Time         `json:"createdAt"`
	UpdatedAt  time.Time         `json:"updatedAt"`
	UsedAt     time.Time         `json:"usedAt"`
	// ExpiresAt is when the fact ages out unless it is used again; absent when it never does.
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
}

type hitJSON struct {
	Fact     storedFactJSON `json:"fact"`
	Score    float64        `json:"score"`
	Relevant bool           `json:"relevant"`
}

type claimRequest struct {
	ID    string `json:"id"`
	Owner string `json:"owner"`
	Title string `json:"title"`
}

type claimResponse struct {
	Won   bool `json:"won"`
	Owned bool `json:"owned"`
}

type turnRequest struct {
	ID    string `json:"id"`
	Owner string `json:"owner"`
	Role  string `json:"role"`
	Text  string `json:"text"`
	Crew  string `json:"crew,omitempty"`
}

type emptyResponse struct{}

type listConversationsRequest struct {
	Owner string    `json:"owner"`
	Since time.Time `json:"since"`
	Limit int       `json:"limit"`
}

type conversationJSON struct {
	ID        string     `json:"id"`
	Title     string     `json:"title"`
	CreatedAt time.Time  `json:"createdAt"`
	UpdatedAt time.Time  `json:"updatedAt"`
	Turns     []turnJSON `json:"turns,omitempty"`
}

type turnJSON struct {
	Role string    `json:"role"`
	Text string    `json:"text"`
	Crew string    `json:"crew,omitempty"`
	At   time.Time `json:"at"`
}

type listConversationsResponse struct {
	Conversations []conversationJSON `json:"conversations"`
}

type getConversationRequest struct {
	ID    string `json:"id"`
	Owner string `json:"owner"`
}

type writeRequest struct {
	Scope scopeJSON `json:"scope"`
	Fact  factJSON  `json:"fact"`
	// Mode is "add" (fail with 409 when a live fact has the id), "edit" (fail with 404 when none does), or
	// empty (create, merge or replace). The condition and the write are one atomic step.
	Mode string `json:"mode,omitempty"`
}

type writeResponse struct {
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
}

type recallQueryJSON struct {
	Text   string    `json:"text"`
	Vector []float32 `json:"vector,omitempty"`
	K      int       `json:"k"`
}

type recallRequest struct {
	Scope scopeJSON       `json:"scope"`
	Query recallQueryJSON `json:"query"`
}

type recallResponse struct {
	Hits []hitJSON `json:"hits"`
}

type promoteRequest struct {
	Crew string `json:"crew"`
}

type promoteResponse struct {
	Promoted int `json:"promoted"`
}

type deleteRequest struct {
	Scope scopeJSON `json:"scope"`
	ID    string    `json:"id"`
}

type deleteResponse struct {
	Deleted bool `json:"deleted"`
}

type forgottenRequest struct {
	Scope scopeJSON `json:"scope"`
	IDs   []string  `json:"ids"`
}

type forgottenResponse struct {
	Forgotten []string `json:"forgotten"`
}

type exportRequest struct {
	Scope scopeJSON `json:"scope"`
}

type exportResponse struct {
	Facts []storedFactJSON `json:"facts"`
}

type eraseScopeRequest struct {
	Scope scopeJSON `json:"scope"`
}

type unembeddedRequest struct {
	Limit int `json:"limit"`
}

type pendingJSON struct {
	Handle string `json:"handle"`
	Text   string `json:"text"`
}

type unembeddedResponse struct {
	Pending []pendingJSON `json:"pending"`
}

type vectorRequest struct {
	Handle string    `json:"handle"`
	Vector []float32 `json:"vector"`
}

type auditAppendRequest struct {
	Principal string   `json:"principal,omitempty"`
	Action    string   `json:"action"`
	Objects   []string `json:"objects,omitempty"`
}

type auditListRequest struct {
	Principal string    `json:"principal,omitempty"`
	Action    string    `json:"action,omitempty"`
	Since     time.Time `json:"since"`
	Limit     int       `json:"limit"`
}

type auditRecordJSON struct {
	At            time.Time `json:"at"`
	PrincipalHash string    `json:"principalHash,omitempty"`
	Action        string    `json:"action"`
	Objects       []string  `json:"objects,omitempty"`
}

type auditListResponse struct {
	Entries []auditRecordJSON `json:"entries"`
}

type fitnessJSON struct {
	RunID    string    `json:"runId"`
	Crew     string    `json:"crew"`
	Suite    string    `json:"suite"`
	Scenario string    `json:"scenario"`
	Score    float64   `json:"score"`
	At       time.Time `json:"at"`
}

type fitnessAppendResponse struct {
	Inserted bool `json:"inserted"`
}

type fitnessHistoryRequest struct {
	Crew     string    `json:"crew"`
	Scenario string    `json:"scenario,omitempty"`
	Since    time.Time `json:"since"`
	Limit    int       `json:"limit"`
}

type fitnessHistoryResponse struct {
	Scores []fitnessJSON `json:"scores"`
}

type eraseConversationRequest struct {
	ID string `json:"id"`
}

type erasePrincipalRequest struct {
	Principal string `json:"principal"`
}

type eraseResponse struct {
	Conversations  int `json:"conversations"`
	Facts          int `json:"facts"`
	SourcesDropped int `json:"sourcesDropped"`
}

type capabilitiesResponse struct {
	SemanticRecall bool `json:"semanticRecall"`
	VectorDim      int  `json:"vectorDim"`
	People         bool `json:"people"`
}
