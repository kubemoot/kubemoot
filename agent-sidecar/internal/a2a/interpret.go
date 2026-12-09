package a2a

import (
	"encoding/json"
	"strings"

	sdk "github.com/a2aproject/a2a-go/v2/a2a"

	"github.com/kubemoot/kubemoot/operator/pkg/secretscreen"
)

// Signals the sidecar publishes for a turn, as the bus contract names them.
const (
	SignalAgree      = "agree"
	SignalConcern    = "concern"
	SignalBlock      = "block"
	SignalFailure    = "failure"
	SignalStandAside = "stand_aside"
	// FailureEmpty is the failureType of a reply with no content; empty is never a silent stand aside.
	FailureEmpty = "empty_result"
	// FailureHarness is the failureType of a harness task that ended failed or unfinished.
	FailureHarness = "harness_failed"
)

// Evidence is what a harness says its answer rests on. An entry is a tool and a note, or, when
// the crew declares spec.claims.sourced, a claim (one factual statement) and the refs that back
// it: stored-result keys of the agent's calls or labels of documents it was given. An entry
// without a claim reads exactly as it always has.
type Evidence struct {
	Tool  string   `json:"tool,omitempty"`
	Note  string   `json:"note,omitempty"`
	Claim string   `json:"claim,omitempty"`
	Refs  []string `json:"refs,omitempty"`
}

// UnmarshalJSON reads an entry. The claim and its refs are read leniently: a claim that is not
// text is no claim, a refs value that is one string is that one ref, and a ref that is not text
// is left out, so a harness's malformed claim never loses the entry or the turn's result. A
// claim whose refs are missing or unreadable reaches the readers as a claim with no refs, which
// they mark unsupported. Tool and note keep their strict reading.
func (e *Evidence) UnmarshalJSON(data []byte) error {
	var raw struct {
		Tool  string          `json:"tool"`
		Note  string          `json:"note"`
		Claim json.RawMessage `json:"claim"`
		Refs  json.RawMessage `json:"refs"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	e.Tool, e.Note, e.Claim, e.Refs = raw.Tool, raw.Note, "", nil
	_ = json.Unmarshal(raw.Claim, &e.Claim)
	e.Refs = lenientRefs(raw.Refs)
	return nil
}

// lenientRefs is the items of a JSON array (a blank one for an item that is not text), or the one
// text of a JSON string; nil otherwise.
func lenientRefs(raw json.RawMessage) []string {
	var one string
	if json.Unmarshal(raw, &one) == nil {
		return []string{one}
	}
	var items []any
	if json.Unmarshal(raw, &items) != nil {
		return nil
	}
	var refs []string
	for _, item := range items {
		s, _ := item.(string) // a ref that is not text stays as a blank one, which resolves to nothing
		refs = append(refs, s)
	}
	return refs
}

// WithoutClaims is the entries as they were before claims existed: each without its claim and
// refs, an entry that held only a claim as the empty entry it was. The sidecar publishes this when the crew
// has not turned claims on.
func WithoutClaims(in []Evidence) []Evidence {
	var out []Evidence
	for _, e := range in {
		switch {
		case e.Claim == "" && len(e.Refs) == 0:
			out = append(out, e)
		default: // what it was before claims existed: its tool and note, an empty entry when it had neither
			out = append(out, Evidence{Tool: e.Tool, Note: e.Note})
		}
	}
	return out
}

// Outcome is what the sidecar publishes for a turn.
type Outcome struct {
	// Signal is agree, concern, block, stand_aside or failure.
	Signal      string
	Content     string
	Reason      string
	FailureType string
	Evidence    []Evidence
}

// Interpret applies the design's table to a harness reply. A transport error is a failure, never
// silence.
func Interpret(r Result, sendErr error) Outcome {
	if sendErr != nil {
		return Outcome{Signal: SignalFailure, FailureType: "harness_error", Reason: sendErr.Error()}
	}
	switch r.State {
	case sdk.TaskStateCompleted:
		return fromParts(parts(r))
	case sdk.TaskStateRejected:
		return Outcome{Signal: SignalStandAside, Reason: "rejected"}
	case sdk.TaskStateInputRequired, sdk.TaskStateAuthRequired:
		return Outcome{Signal: SignalFailure, FailureType: "input_required"}
	case sdk.TaskStateCanceled:
		return Outcome{Signal: SignalFailure, FailureType: "harness_canceled"}
	default:
		return Outcome{Signal: SignalFailure, FailureType: FailureHarness, Reason: failureReason(r)}
	}
}

// reasonRunes is the most characters of the harness's own message a failure reason carries.
const reasonRunes = 500

// truncateRunes cuts s to at most n characters, marking the cut.
func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "..."
}

// failureReason is why a harness task did not finish: the state, and the harness's own words
// (its status message) when it gave any, so a failed turn says what failed.
func failureReason(r Result) string {
	if r.Message == nil {
		return r.State.String()
	}
	var text strings.Builder
	for _, p := range r.Message.Parts {
		text.WriteString(p.Text())
	}
	if said := strings.Join(strings.Fields(secretscreen.Redact(text.String())), " "); said != "" {
		return r.State.String() + ": " + truncateRunes(said, reasonRunes)
	}
	return r.State.String()
}

// parts are the content parts of a finished result: the artifacts', else the final message's.
func parts(r Result) []*sdk.Part {
	if len(r.Parts) > 0 {
		return r.Parts
	}
	if r.Message != nil {
		return r.Message.Parts
	}
	return nil
}

var terminal = map[string]bool{SignalAgree: true, SignalConcern: true, SignalBlock: true, SignalStandAside: true}

func fromParts(ps []*sdk.Part) Outcome {
	var text strings.Builder
	for _, p := range ps {
		if v := p.Data(); v != nil {
			if o, ok := fromData(v); ok {
				return o
			}
			continue
		}
		text.WriteString(p.Text())
	}
	if strings.TrimSpace(text.String()) == "" {
		return Outcome{Signal: SignalFailure, FailureType: FailureEmpty}
	}
	return Outcome{Signal: SignalAgree, Content: text.String()}
}

// fromData reads the turn profile's result data part. A data part that is not a result (no
// recognized signal) is ignored, so the text parts still count.
func fromData(v any) (Outcome, bool) {
	raw, err := json.Marshal(v)
	if err != nil {
		return Outcome{}, false
	}
	var d struct {
		Signal   string     `json:"signal"`
		Content  string     `json:"content"`
		Reason   string     `json:"reason"`
		Evidence []Evidence `json:"evidence"`
	}
	if err := json.Unmarshal(raw, &d); err != nil || !terminal[d.Signal] {
		return Outcome{}, false
	}
	if d.Signal != SignalStandAside && strings.TrimSpace(d.Content) == "" {
		return Outcome{Signal: SignalFailure, FailureType: FailureEmpty}, true
	}
	return Outcome{Signal: d.Signal, Content: d.Content, Reason: d.Reason, Evidence: d.Evidence}, true
}
