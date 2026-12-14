/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package bus

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf16"
)

// PerformanceBucket is the NATS KV bucket holding SchedulerPerformance entries,
// one per server, model, and agent.
const PerformanceBucket = "kubemoot_scheduler_performance"

// PerformanceKey is the key of one agent's entry for a model on a server.
func PerformanceKey(server, model, agent string) string {
	return KeyToken(server) + "." + KeyToken(model) + "." + KeyToken(agent)
}

// PerformanceKeyPrefix starts the key of every entry about the server.
func PerformanceKeyPrefix(server string) string { return KeyToken(server) + "." }

// QualityBucket is the NATS KV bucket holding ModelQuality entries, one per model
// build and kind of work.
const QualityBucket = "kubemoot_model_quality"

// QualityKey is the key of a model build's entry for a kind of work:
// <build id escaped>.<work>. The build id is a model's weights, never a server.
func QualityKey(buildID string, work Work) string {
	return KeyToken(buildID) + "." + string(work)
}

// CalibrationBucket is the NATS KV bucket holding ModelCalibration entries, one per
// model build and accelerator class.
const CalibrationBucket = "kubemoot_model_calibration"

// CalibrationKey is the key of a model build's entry for an accelerator class:
// <build id escaped>.<class escaped>. The build is a model's weights and the class
// what kind of accelerator measured it, never a server.
func CalibrationKey(buildID, class string) string {
	return KeyToken(buildID) + "." + KeyToken(class)
}

// ConversationsBucket is the NATS KV bucket holding each conversation's history: the crew's own,
// "<ConversationsBase>_<crew>". The owner records are in ConversationOwnersBucket.
func ConversationsBucket(crew string) string { return CrewAsset(ConversationsBase, crew) }

// ConversationOwnerKey is the key of a conversation's owner record in ConversationOwnersBucket:
// own.<namespace>.<conversationId>. A conversation belongs to the namespace's Moot, not to a
// crew: the same conversation may be asked of several crews, and one person owns it in all of
// them. Its history is per crew, under conv.<namespace>.<crew>.<conversationId>.
func ConversationOwnerKey(namespace, conversationID string) string {
	return ConversationOwnerPrefix(namespace) + conversationID
}

// ConversationOwnerPrefix starts the key of every owner record of a namespace.
func ConversationOwnerPrefix(namespace string) string {
	return "own." + namespace + "."
}

// ConversationHistoryNamespacePrefix starts the key of every conversation history of every crew of
// a namespace: conv.<namespace>.
func ConversationHistoryNamespacePrefix(namespace string) string {
	return "conv." + namespace + "."
}

// ConversationIDOfHistoryKey is the conversation id in a history key of namespace, "" when the key
// is not one: the key is conv.<namespace>.<crew>.<conversationId>.
func ConversationIDOfHistoryKey(namespace, key string) string {
	rest, ok := strings.CutPrefix(key, ConversationHistoryNamespacePrefix(namespace))
	if !ok {
		return ""
	}
	_, id, ok := strings.Cut(rest, ".")
	if !ok {
		return ""
	}
	return id
}

// DecodeConversationOwner reads an owner record's value. ok is false when the value cannot
// be read: such a record owns nothing, so the conversation is the operator's. Every reader
// of owner records decodes through here.
func DecodeConversationOwner(value []byte) (owner Principal, ok bool) {
	var rec ConversationOwner
	if err := json.Unmarshal(value, &rec); err != nil || rec.Owner.Kind == "" {
		return Principal{}, false
	}
	return rec.Owner, true
}

// ConversationNeedsKey is the key of the record of the connected accounts a conversation's
// latest turn was refused for, in ConversationsBucket: needs.<namespace>.<crew>.<conversationId>.
// The gateway's delete of a conversation removes it with the history and the owner record.
func ConversationNeedsKey(namespace, crew, conversationID string) string {
	return "needs." + namespace + "." + crew + "." + conversationID
}

// NeedsAccounts is the value of a ConversationNeedsKey record: for each account name, when a
// tool call was last refused for it, RFC 3339 with fractional seconds in UTC. An account belongs
// to the turn that was running at that time, so a turn that began later ignores it.
type NeedsAccounts struct {
	Refused map[string]string `json:"refused"`
}

// ConversationHistoryKey is the key of a conversation's history in ConversationsBucket.
func ConversationHistoryKey(namespace, crew, conversationID string) string {
	return ConversationHistoryPrefix(namespace, crew) + conversationID
}

// ConversationHistoryPrefix starts the key of every conversation history of a crew. It is
// the one place the prefix is spelled: crewscope's ConversationPrefix returns it.
func ConversationHistoryPrefix(namespace, crew string) string {
	return "conv." + namespace + "." + crew + "."
}

// KeyToken encodes a free-form name (a model such as qwen3:14b, an agent id) into a
// NATS KV key token exactly as the agent runtime's ModelKeys.token does: letters,
// digits and '-' pass through; any other UTF-16 code unit becomes '_' and two hex
// digits, or '__' and four above U+00FF. So qwen3:14b becomes qwen3_3a14b. It walks
// UTF-16 code units, as Java does, so a character outside the Basic Multilingual
// Plane encodes as its two surrogates in both runtimes.
func KeyToken(name string) string {
	if name == "" {
		return "_"
	}
	var b strings.Builder
	for _, u := range utf16.Encode([]rune(name)) {
		switch {
		case u < 128 && (isLetterOrDigit(u) || u == '-'):
			b.WriteByte(byte(u))
		case u <= 0xff:
			fmt.Fprintf(&b, "_%02x", u)
		default:
			fmt.Fprintf(&b, "__%04x", u)
		}
	}
	return b.String()
}

// ModelLifecycleSubjectPrefix starts the NATS subject an agent sends a
// ModelLifecycleRequest to; the server's token follows.
const ModelLifecycleSubjectPrefix = "kubemoot.server.model."

// ModelLifecycleSubject is the subject of requests to make a model ready on, or
// release it from, the server. The token is escaped as KeyToken does, which the
// agent runtime's ModelKeys.token matches, so a server name with a dot stays one token.
func ModelLifecycleSubject(server string) string {
	return ModelLifecycleSubjectPrefix + KeyToken(server)
}

func isLetterOrDigit(u uint16) bool {
	return (u >= 'a' && u <= 'z') || (u >= 'A' && u <= 'Z') || (u >= '0' && u <= '9')
}

// MootBudgetBucket is the NATS KV bucket of the Moot budget meter, in the cluster-scope KUBEMOOT
// account. Two keys per Moot, each with one writer: the operator writes <namespace>.limits (the
// limits and the window length, from the Moot), and the placement service writes <namespace>.used
// (what the window has used, by compare-and-set).
const MootBudgetBucket = "kubemoot_moot_budget"

// The key suffixes of a Moot's budget entries.
const (
	// MootBudgetLimitsSuffix ends the key the operator writes.
	MootBudgetLimitsSuffix = "limits"
	// MootBudgetUsedSuffix ends the key the placement service writes.
	MootBudgetUsedSuffix = "used"
)

// MootBudgetLimitsKey is the key of a Moot's limits: <namespace>.limits. A namespace name has no dot, so the
// key is unambiguous.
func MootBudgetLimitsKey(namespace string) string { return namespace + "." + MootBudgetLimitsSuffix }

// MootBudgetUsedKey is the key of a Moot's use in the current window: <namespace>.used.
func MootBudgetUsedKey(namespace string) string { return namespace + "." + MootBudgetUsedSuffix }

// MootBudgetNamespace is the namespace a budget key belongs to, and false for a key that is not one.
func MootBudgetNamespace(key string) (string, bool) {
	ns, suffix, ok := strings.Cut(key, ".")
	return ns, ok && ns != "" && (suffix == MootBudgetLimitsSuffix || suffix == MootBudgetUsedSuffix)
}

// MootBudgetLimits is the value of <namespace>.limits. A figure of 0 means that dimension is not limited.
type MootBudgetLimits struct {
	// WindowMs is the length of the budget window in milliseconds.
	WindowMs int64 `json:"windowMs"`
	// Tokens is the prompt plus completion tokens per window; 0 is not limited.
	Tokens int64 `json:"tokens,omitempty"`
	// AcceleratorMs is the milliseconds of model call time per window; 0 is not limited.
	AcceleratorMs int64 `json:"acceleratorMs,omitempty"`
}

// MootBudgetUsed is the value of <namespace>.used: the use in the window that began at WindowStart.
type MootBudgetUsed struct {
	// WindowStart is when the window began, in epoch milliseconds.
	WindowStart int64 `json:"windowStart"`
	// Tokens is the prompt and completion tokens the model servers reported in the window.
	Tokens int64 `json:"tokens"`
	// AcceleratorMs is the milliseconds of model call time counted in the window.
	AcceleratorMs int64 `json:"acceleratorMs"`
}
