/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package bus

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

	// ChatStream is the one stream of a namespace account that is not per crew: chat subjects
	// (kubemoot.chat.<namespace>.<agent>) are addressed by agent, and no agent holds a consumer on it.
	ChatStream = "KUBEMOOT_CHAT"

	// KV buckets.
	AgentStateBase       = "kubemoot_agent_state"
	ConversationsBase    = "kubemoot_conversations"
	CoordinatorLeaseBase = "kubemoot_coordinator_leases"
	LatencyBase          = "kubemoot_latency"
	CrewMemoryBase       = "kubemoot_crew_memory"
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
