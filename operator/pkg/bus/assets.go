/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package bus

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// The bases of the assets every crew owns inside its namespace's NATS account. A crew's asset is
// "<base>_<crew>": every JetStream API subject then carries the crew's own stream or bucket name,
// which is what a user's permissions can name. A filter inside a request body (stream info with a
// subject filter) cannot be narrowed by a permission, so a shared bucket would name every crew's
// keys to anyone allowed to ask about it. A crew name is a DNS label and holds no underscore, so
// "<base>_<crew>" cannot collide with another base and crew.
const (
	// Streams.
	DiscussStreamBase     = "KUBEMOOT_DISCUSS"
	CoordinatorStreamBase = "KUBEMOOT_COORDINATOR"
	RequestStreamBase     = "KUBEMOOT_REQUEST"
	RecruitStreamBase     = "KUBEMOOT_RECRUIT"

	// ChatStream is the one stream of a namespace account that is not per crew: chat subjects
	// (kubemoot.chat.<namespace>.<agent>) are addressed by agent, and no agent holds a consumer on it.
	ChatStream = "KUBEMOOT_CHAT"

	// KV buckets.
	AgentStateBase       = "kubemoot_agent_state"
	ConversationsBase    = "kubemoot_conversations"
	CoordinatorLeaseBase = "kubemoot_coordinator_leases"
	LatencyBase          = "kubemoot_latency"
	CrewResumesBase      = "kubemoot_crew_resumes"
	ScheduledBase        = "kubemoot_scheduled"

	// ConversationOwnersBucket is the one KV bucket of a namespace account that is not per crew: a
	// conversation belongs to the namespace's Moot, so its owner record (own.<namespace>.<id>) is read
	// and written through the door, and no agent holds a grant on it.
	ConversationOwnersBucket = "kubemoot_conversation_owners"

	// Object stores.
	WorkspaceBase        = "kubemoot_workspace"
	FitnessArtifactsBase = "kubemoot_fitness_artifacts"
)

// CrewAsset is the name of a crew's own asset of the given base.
func CrewAsset(base, crew string) string { return base + "_" + crew }

// DiscussStream is the crew's discussion stream.
func DiscussStream(crew string) string { return CrewAsset(DiscussStreamBase, crew) }

// CoordinatorStream is the crew's coordinator decision log.
func CoordinatorStream(crew string) string { return CrewAsset(CoordinatorStreamBase, crew) }

// RequestStream is the crew's work queue of requests from its door.
func RequestStream(crew string) string { return CrewAsset(RequestStreamBase, crew) }

// RecruitStream is the crew's queue of requests for help, published by its door and taken by the operator.
func RecruitStream(crew string) string { return CrewAsset(RecruitStreamBase, crew) }

// The Moot store's assets inside its Moot's namespace account. The operator creates every one and the store only binds
// them (the store's user may create nothing). Names are "<prefix>_<kind>[_<crew>]".
const (
	// MootStorePrefix is the prefix the operator's store assets carry.
	MootStorePrefix = "mootstore"
	// MootStoreCrewKeyPrefix starts the key, in the store's meta bucket, that names a crew the operator made assets for.
	MootStoreCrewKeyPrefix = "crew."
)

// MootStoreKVKinds are the kinds of the store's namespace-wide buckets.
var MootStoreKVKinds = []string{"conv", "mfact", "pfact", "tfact", "index", "meta", "guard"}

// MootStoreName is the name of a store asset of the given kind, for a crew when one is given.
func MootStoreName(prefix, kind string, crew ...string) string {
	return strings.Join(append([]string{prefix, kind}, crew...), "_")
}

// MootStoreStream is the name of the store's stream of a kind ("turns" or "audit").
func MootStoreStream(kind string) string { return MootStorePrefix + "_" + kind }

// MootStoreSubject is the subject space of a store stream: "<prefix>.<kind>.>".
func MootStoreSubject(kind string) string { return MootStorePrefix + "." + kind + ".>" }

// RequesterDigest is the digest a request for help and a decision carry in place of a person: the lowercase
// hexadecimal SHA-256 of the UTF-8 bytes of the person's pseudonymous id (Principal.id). The runtime computes the
// same value for a request, and vectors/requester-digest.json holds the vectors both sides test.
func RequesterDigest(personID string) string {
	sum := sha256.Sum256([]byte(personID))
	return hex.EncodeToString(sum[:])
}
