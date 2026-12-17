package a2a

import (
	"strings"

	"github.com/kubemoot/kubemoot/operator/pkg/callerline"
	"github.com/kubemoot/kubemoot/operator/pkg/promptfiles"

	sdk "github.com/a2aproject/a2a-go/v2/a2a"
)

// The phases a turn runs in, as the turn profile names them.
const (
	PhaseEvaluating = "EVALUATING"
	PhaseReview     = "REVIEW"
)

// TurnInput is the Kubemoot turn profile data part the sidecar sends with the question.
type TurnInput struct {
	Profile string `json:"profile"`
	// Kind is discussion or chat.
	Kind  string `json:"kind"`
	Agent string `json:"agent"`
	Crew  string `json:"crew"`
	Role  string `json:"role,omitempty"`
	Phase string `json:"phase"`
	// Instructions are the agent's assembled instructions (the PromptModules, plus the bodies of the
	// skills the coordinator selected).
	Instructions string         `json:"instructions,omitempty"`
	Thread       []ThreadEntry  `json:"thread,omitempty"`
	Models       map[string]any `json:"models,omitempty"`
	// TurnKey is sent back as the OpenAI API key and the MCP bearer token, so the sidecar can
	// attribute each call to its turn.
	TurnKey         string `json:"turnKey"`
	DeadlineSeconds int    `json:"deadlineSeconds"`
	// Now is the time the turn was handed over (RFC 3339), for a harness without a time tool.
	Now string `json:"now,omitempty"`
	// RequestDate (YYYY-MM-DD, fixed when the question arrived) and TimeZone are the requester's,
	// when the bus message carried them.
	RequestDate string `json:"requestDate,omitempty"`
	TimeZone    string `json:"timeZone,omitempty"`
	// Context is the one line every turn starts with: the asker's date and zone, and the crew's
	// namespace and name. A harness puts it in front of the question as it is.
	Context string `json:"context,omitempty"`
}

// ContextLine is the turn context line, for example "Today is 2026-11-20 (America/New_York).
// Your namespace is crew-homelab-pilot. You are part of the crew homelab-pilot." A part that is not known is left
// out. It carries the date and never a clock time, so it is the same for every turn of a
// discussion. caller is the sentence that says who is asking (callerline.Sentence), added at the
// end; empty adds nothing, which is every crew's default. The words are the prompt file
// turn-context.md in prompts, the file the native agents read too (agent-runtime, TurnContext); a
// missing file or section is an error.
func ContextLine(prompts promptfiles.Dir, requestDate, timeZone, namespace, crew, caller string) (string, error) {
	var parts []string
	if requestDate != "" {
		today, err := todayOf(prompts, requestDate, timeZone)
		if err != nil {
			return "", err
		}
		parts = append(parts, today)
	}
	place, err := placeOf(prompts, namespace, crew)
	if err != nil {
		return "", err
	}
	if place != "" {
		parts = append(parts, place)
	}
	if caller != "" {
		parts = append(parts, caller)
	}
	return strings.Join(parts, " "), nil
}

func todayOf(prompts promptfiles.Dir, requestDate, timeZone string) (string, error) {
	if timeZone == "" {
		return prompts.Render(callerline.TurnContextFile, "today", map[string]string{"date": requestDate})
	}
	return prompts.Render(callerline.TurnContextFile, "today-zone",
		map[string]string{"date": requestDate, "zone": timeZone})
}

// placeOf states where the agent runs, one sentence per fact, so a small model cannot take the
// crew's name for the namespace.
func placeOf(prompts promptfiles.Dir, namespace, crew string) (string, error) {
	var sentences []string
	for _, fact := range []struct{ section, key, value string }{
		{"namespace", "namespace", namespace}, {"crew", "crew", crew},
	} {
		if fact.value == "" {
			continue
		}
		sentence, err := prompts.Render(callerline.TurnContextFile, fact.section, map[string]string{fact.key: fact.value})
		if err != nil {
			return "", err
		}
		sentences = append(sentences, sentence)
	}
	return strings.Join(sentences, " "), nil
}

// ThreadEntry is one earlier message on the thread.
type ThreadEntry struct {
	Agent   string `json:"agent"`
	Type    string `json:"type"`
	Content string `json:"content"`
}

// NewTurn builds the A2A message for one turn: the question as text and the profile as data.
func NewTurn(threadID, question string, in TurnInput) *sdk.Message {
	in.Profile = ProfileURI
	m := sdk.NewMessage(sdk.MessageRoleUser, sdk.NewTextPart(question), sdk.NewDataPart(in))
	m.ContextID = threadID
	return m
}
