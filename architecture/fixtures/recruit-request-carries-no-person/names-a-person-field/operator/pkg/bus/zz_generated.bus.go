package bus

type RecruitRequest struct {
	RequestID string `json:"requestId"`

	ThreadID string `json:"threadId"`

	ConversationID string `json:"conversationId,omitempty"`

	Scope string `json:"scope"`

	Purpose string `json:"purpose"`

	Question string `json:"question"`

	RequesterHash string `json:"requesterHash"`
}
