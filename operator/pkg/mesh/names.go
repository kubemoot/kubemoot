/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package mesh

import (
	"fmt"
	"os"
	"slices"
	"strings"
)

// The names the sidecar uses on the bus. The formats are the bus contract's (asyncapi.yaml);
// the operator's pkg/crewscope builds the same subjects for its own use.
const (
	// AgentStateBucket is the KV bucket holding each agent's liveness heartbeat.
	AgentStateBucket = "kubemoot_agent_state"
	// ArtifactBucket is the Object Store bucket the discussion's workspace was stored in before it
	// was renamed. Nothing writes to it; it is read, listed and cleaned until its TTL drains it.
	ArtifactBucket = "kubemoot_discussion_artifacts"
	// WorkspaceBucket is the discussion workspace's bucket: every writer stores into it.
	// Permissions name both buckets so a thread that spans the change keeps working.
	WorkspaceBucket = "kubemoot_workspace"
	// BroadcastChannel is the channel the coordinator's steps go to.
	BroadcastChannel = "broadcast"
)

// DiscussSubject is kubemoot.discuss.<namespace>.<crew>.<channel>.<threadId>.
func (i Identity) DiscussSubject(channel, threadID string) string {
	return fmt.Sprintf("kubemoot.discuss.%s.%s.%s.%s", i.Namespace, i.Crew, channel, threadID)
}

// DiscussWildcard matches every discussion subject of the agent's crew.
func (i Identity) DiscussWildcard() string {
	return fmt.Sprintf("kubemoot.discuss.%s.%s.>", i.Namespace, i.Crew)
}

// DiscussFilters are the subjects the agent's durable consumer filters on: the broadcast
// channel and each channel the agent listens on.
// Each channel appears once: JetStream refuses a consumer whose filters overlap.
func (i Identity) DiscussFilters() []string {
	out := make([]string, 0, 1+len(i.Channels))
	for _, ch := range append([]string{BroadcastChannel}, i.Channels...) {
		if f := i.channelFilter(ch); !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	return out
}

func (i Identity) channelFilter(channel string) string {
	return fmt.Sprintf("kubemoot.discuss.%s.%s.%s.>", i.Namespace, i.Crew, channel)
}

// Listens reports whether the agent listens on a channel: broadcast, or one it declares.
func (i Identity) Listens(channel string) bool {
	return channel == BroadcastChannel || slices.Contains(i.Channels, channel)
}

// LifecycleSubject is kubemoot.lifecycle.<namespace>.<crew>.<signal>.<agent>, for the waking
// and ready signals.
func (i Identity) LifecycleSubject(signal string) string {
	return fmt.Sprintf("kubemoot.lifecycle.%s.%s.%s.%s", i.Namespace, i.Crew, signal, i.Agent)
}

// ArtifactSubject is kubemoot.artifacts.<namespace>.<crew>.<threadId>.
func (i Identity) ArtifactSubject(threadID string) string {
	return fmt.Sprintf("kubemoot.artifacts.%s.%s.%s", i.Namespace, i.Crew, threadID)
}

// ArtifactKey is the Object Store key of a spilled contribution:
// <namespace>/<crew>/<threadId>/<agent>/<signal>-<id>.
func (i Identity) ArtifactKey(threadID, signal, id string) string {
	return fmt.Sprintf("%s/%s/%s/%s/%s-%s", i.Namespace, i.Crew, threadID, i.Agent, signal, id)
}

// HeartbeatKey is the kubemoot_agent_state key <namespace>.<agent>.
func (i Identity) HeartbeatKey() string { return i.Namespace + "." + i.Agent }

// ConsumerName is the name of the agent's durable JetStream consumer. A durable name cannot
// hold a dot, a wildcard, a space or a slash; the identity's tokens hold none, so joining them
// with hyphens is enough.
func (i Identity) ConsumerName() string {
	return strings.Join([]string{"sidecar", i.Namespace, i.Crew, i.Agent}, "-")
}

// Per-crew assets (SPIKE S1). Inside one namespace account every crew owns its streams and
// buckets, so a permission can name them: the JetStream API subjects carry the stream name, while
// a filter inside a request body (stream info with a subject filter) cannot be narrowed by one.
// A crew name is a DNS label and holds no underscore, so "<prefix>_<crew>" cannot collide with
// another prefix and crew.
const (
	crewMemoryPrefix    = "kubemoot_crew_memory_"
	crewStatePrefix     = "kubemoot_agent_state_"
	crewWorkspacePrefix = "kubemoot_workspace_"
	crewDiscussPrefix   = "KUBEMOOT_DISCUSS_"
)

// CrewMemoryBucket is the crew's memory KV bucket.
func (i Identity) CrewMemoryBucket() string { return crewMemoryPrefix + i.Crew }

// CrewStateBucket is the crew's agent state (heartbeat) KV bucket.
func (i Identity) CrewStateBucket() string { return crewStatePrefix + i.Crew }

// CrewWorkspaceBucket is the crew's workspace Object Store bucket.
func (i Identity) CrewWorkspaceBucket() string { return crewWorkspacePrefix + i.Crew }

// CrewDiscussStream is the crew's discussion stream.
func (i Identity) CrewDiscussStream() string { return crewDiscussPrefix + i.Crew }

// InboxPrefix is the reply-subject prefix of one component's connection. Every user in the
// account must hold a prefix of its own: a grant on "_INBOX.>" lets a user read the replies
// addressed to every other user, including their JetStream answers.
func (i Identity) InboxPrefix(component string) string {
	return fmt.Sprintf("_INBOX.%s.%s.%s", i.Crew, i.Agent, component)
}

// AgentDeliverSubject is the delivery subject of the agent-runtime's push consumer.
func (i Identity) AgentDeliverSubject() string { return i.InboxPrefix("agent") + ".deliver" }

// AgentConsumerName is the durable consumer the agent-runtime binds.
func (i Identity) AgentConsumerName() string {
	return strings.Join([]string{"agent", i.Namespace, i.Crew, i.Agent}, "-")
}

// PerCrewAssetsEnv turns the per-crew layout on for a component (SPIKE S1: the real layout reads it
// from the contract the operator writes).
const PerCrewAssetsEnv = "KUBEMOOT_BUS_PER_CREW_ASSETS"

// StateBucket is the heartbeat bucket the agent writes: its crew's in the per-crew layout.
func (i Identity) StateBucket() string {
	if os.Getenv(PerCrewAssetsEnv) == "true" {
		return i.CrewStateBucket()
	}
	return AgentStateBucket
}
