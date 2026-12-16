package bus

type RecruitRequest struct {
	RequestID string `json:"requestId"`

	ThreadID string `json:"threadId"`

	Purpose string `json:"purpose"`

	RequesterHash string `json:"requesterHash"`
}
