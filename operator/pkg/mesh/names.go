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
	"slices"
	"strings"

	"github.com/kubemoot/kubemoot/operator/pkg/bus"
)

// The names the sidecar uses on the bus. The formats are the bus contract's (asyncapi.yaml);
// the operator's pkg/crewscope builds the same subjects for its own use.
const (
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

// The streams and buckets of the crew inside its namespace's account. Every one is the crew's
// own (pkg/bus/assets.go says why): a permission names the asset in the JetStream API subject.

// DiscussStream is the crew's discussion stream.
func (i Identity) DiscussStream() string { return bus.DiscussStream(i.Crew) }

// CoordinatorStream is the crew's coordinator decision log.
func (i Identity) CoordinatorStream() string { return bus.CoordinatorStream(i.Crew) }

// RequestStream is the crew's work queue of requests from its door.
func (i Identity) RequestStream() string { return bus.RequestStream(i.Crew) }

// RecruitStream is the crew's queue of requests for help: the crew's door publishes, the operator takes.
func (i Identity) RecruitStream() string { return bus.RecruitStream(i.Crew) }

// StateBucket is the KV bucket of the crew's agent heartbeats.
func (i Identity) StateBucket() string { return bus.CrewAsset(bus.AgentStateBase, i.Crew) }

// ConversationsBucket is the KV bucket of the crew's conversations.
func (i Identity) ConversationsBucket() string { return bus.CrewAsset(bus.ConversationsBase, i.Crew) }

// LeasesBucket is the KV bucket of the crew's coordinator leases.
func (i Identity) LeasesBucket() string { return bus.CrewAsset(bus.CoordinatorLeaseBase, i.Crew) }

// LatencyBucket is the KV bucket of the crew's per-server latency.
func (i Identity) LatencyBucket() string { return bus.CrewAsset(bus.LatencyBase, i.Crew) }

// ResumesBucket is the KV bucket of the crew's agent resumes.
func (i Identity) ResumesBucket() string { return bus.CrewAsset(bus.CrewResumesBase, i.Crew) }

// ScheduledBucket is the KV bucket of the crew's scheduled wake-ups.
func (i Identity) ScheduledBucket() string { return bus.CrewAsset(bus.ScheduledBase, i.Crew) }

// WorkspaceBucket is the Object Store of the crew's discussion workspace.
func (i Identity) WorkspaceBucket() string { return bus.CrewAsset(bus.WorkspaceBase, i.Crew) }

// FitnessBucket is the Object Store of the crew's fitness artifacts.
func (i Identity) FitnessBucket() string { return bus.CrewAsset(bus.FitnessArtifactsBase, i.Crew) }

// The components that hold a NATS user of their own.
const (
	ComponentAgent        = "agent"
	ComponentSidecar      = "sidecar"
	ComponentMaterializer = "materializer"
	ComponentScheduling   = "scheduled"
	ComponentWorkspace    = "workspace-read"
	ComponentFitness      = "fitness"
	// ComponentIndexer is the component label of an indexing Job's pods and the name of its bus user. The
	// label and the user are one name, so a policy that admits the pods and a credential that names them
	// cannot disagree.
	ComponentIndexer = "indexer"
	// ComponentOperator is the operator's connection to one namespace's account.
	ComponentOperator = "operator"
)

// LabelRAGSource is the label of an indexing Job's pods that carries the name of the RAGSource they index.
// The network policy that admits the indexer of one tool index, the controller that labels the pods and
// the ones that select them by it all read this one name.
const LabelRAGSource = "kubemoot.ai/ragsource"

// InboxPrefix is the reply-subject prefix of one component's connection. Every user in the
// account holds a prefix of its own: a grant on "_INBOX.>" would let a user read the replies
// addressed to every other user, including their JetStream answers. A crew-level component (no
// agent) uses "_<component>" in the agent's place; an agent name is a DNS label and holds no
// underscore, so the two shapes cannot overlap.
func (i Identity) InboxPrefix(component string) string {
	if i.Agent == "" {
		return fmt.Sprintf("_INBOX.%s._%s", i.Crew, component)
	}
	return fmt.Sprintf("_INBOX.%s.%s.%s", i.Crew, i.Agent, component)
}

// AgentDeliverSubject is the delivery subject of the agent-runtime's push consumer.
func (i Identity) AgentDeliverSubject() string { return i.InboxPrefix(ComponentAgent) + ".deliver" }

// SidecarDeliverSubject is the delivery subject of the sidecar's push consumer.
func (i Identity) SidecarDeliverSubject() string { return i.InboxPrefix(ComponentSidecar) + ".deliver" }

// AgentConsumerName is the durable consumer the agent-runtime binds.
func (i Identity) AgentConsumerName() string {
	return strings.Join([]string{"agent", i.Namespace, i.Crew, i.Agent}, "-")
}

// RecruitConsumer is the operator's durable consumer of the crew's recruit queue: recruit-<ns>-<crew>.
func (i Identity) RecruitConsumer() string {
	return strings.Join([]string{"recruit", i.Namespace, i.Crew}, "-")
}

// RequestConsumer is the durable pull consumer of the crew's request queue: request-<ns>-<crew>.
func (i Identity) RequestConsumer() string {
	return strings.Join([]string{"request", i.Namespace, i.Crew}, "-")
}
