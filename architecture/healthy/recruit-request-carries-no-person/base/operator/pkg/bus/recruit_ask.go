package bus

type RecruitAskRequest struct {
	Scope string `json:"scope"`
	Purpose string `json:"purpose"`
	ThreadID       string `json:"threadId"`
	ConversationID string `json:"conversationId"`
}
