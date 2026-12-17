package bus

// RecruitAskRequest is what the crew liaison's request_help tool posts to the Moot's door for a crew's agent.
// The door takes the crew from the verified token and the person from the conversation's owner record, never from
// this body. It holds no brief: the brief of an independent sub-crew is written later, in the agent's own
// ask_crew call.
type RecruitAskRequest struct {
	// Scope is agent (a seat at the crew's table) or crew (an independent sub-crew).
	Scope string `json:"scope"`
	// Templates are the template Agents a seat copies, by name.
	Templates []string `json:"templates,omitempty"`
	// Definition is the crew definition an independent sub-crew is formed from.
	Definition string `json:"definition,omitempty"`
	// Purpose is one sentence on what the help is for.
	Purpose string `json:"purpose"`
	// Memory is moot (the default) or crew-only, for an independent sub-crew.
	Memory string `json:"memory,omitempty"`
	// ThreadID and ConversationID name the calling thread, from the tool call's _meta.
	ThreadID       string `json:"threadId"`
	ConversationID string `json:"conversationId"`
	// RequestID, when set, reads the state of a request the crew made before and makes none: the other fields
	// are not used.
	RequestID string `json:"requestId,omitempty"`
}

// RecruitAskResponse is the door's answer: the final state of the request, its phase while it is not final, or
// why it never began.
type RecruitAskResponse struct {
	// Outcome is the final phase of the Recruitment (Ready, Refused, Failed, Retired or Promoted), pending while
	// it is not final, NotFound for a request id the crew never made, or refused when the door did not publish
	// the request.
	Outcome string `json:"outcome"`
	// Phase is the phase the Recruitment is in while the outcome is pending, such as NeedsApproval or Forming.
	Phase string `json:"phase,omitempty"`
	// RequestID names the request; the Recruitment is <crew>-<requestId>.
	RequestID string `json:"requestId,omitempty"`
	// Reason says why a request was refused or failed.
	Reason string `json:"reason,omitempty"`
	// Crew is the independent sub-crew, once Ready.
	Crew string `json:"crew,omitempty"`
	// Agents are the Agents the request made, once Ready.
	Agents []string `json:"agents,omitempty"`
}

// RecruitmentName is the name of the Recruitment of a crew's request.
func RecruitmentName(crew, requestID string) string { return crew + "-" + requestID }
