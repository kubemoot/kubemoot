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

// Format strings of the JetStream API subjects several profiles grant.
const (
	jsStreamInfoKV = "$JS.API.STREAM.INFO.KV_%s"
	jsStreamInfo   = "$JS.API.STREAM.INFO.%s"
	jsStreamMsgGet = "$JS.API.STREAM.MSG.GET.%s"
	jsConsumerInfo = "$JS.API.CONSUMER.INFO.%s.%s"
)

// Permissions are the NATS subjects one component's user may publish to and subscribe to. Every
// profile names both lists: in a NATS user an empty list means "allow everything", so a profile
// with only a subscribe list would publish anywhere.
//
// Every JetStream API subject in a profile carries the name of one of the crew's own streams or
// buckets, so a grant cannot reach another crew's asset. No profile of an agent-side component holds
// "$JS.API.>", the stream or consumer listings, the creation, update, deletion or purge of a stream
// (the operator creates every asset and every durable consumer), "_INBOX.>", "$SYS.>", or a bare
// ">" or "*". Receivers add the provenance check (see ProvenanceStream) because a consumer's
// delivery subject, carried in the body of its creation request, cannot be narrowed by a grant.
type Permissions struct {
	Publish   []string `json:"publish"`
	Subscribe []string `json:"subscribe"`
}

// CrewPermissions returns what one component of the identity's crew needs on the bus.
func (i Identity) CrewPermissions(component string) Permissions {
	if slices.Contains(Components, component) {
		// A crew-level component belongs to no agent: its inbox and grants name the crew only.
		i.Agent = ""
	}
	switch component {
	case ComponentAgent:
		return i.agentPermissions()
	case ComponentSidecar:
		return i.sidecarPermissions()
	case ComponentMaterializer:
		return i.materializerPermissions()
	case ComponentScheduling:
		return i.schedulingPermissions()
	case ComponentWorkspace:
		return i.workspaceReadPermissions()
	case ComponentFitness:
		return i.fitnessPermissions()
	}
	return Permissions{}
}

// Components are the crew-level components that hold a user: those a Crew's own workloads run as.
var Components = []string{
	ComponentScheduling, ComponentWorkspace, ComponentMaterializer, ComponentFitness,
}

// AgentComponents are the components of one agent's pod.
var AgentComponents = []string{ComponentAgent, ComponentSidecar}

func (i Identity) inbox(component string) string { return i.InboxPrefix(component) + ".>" }

// kvKeys: bucket info (a key listing asks for it) and direct get, the read form of a bucket.
func kvRead(bucket string) []string {
	return []string{
		fmt.Sprintf(jsStreamInfoKV, bucket),
		fmt.Sprintf("$JS.API.DIRECT.GET.KV_%s", bucket),
		fmt.Sprintf("$JS.API.DIRECT.GET.KV_%s.>", bucket),
	}
}

// kvWrite adds the put, delete and purge of any key: all are publishes on the bucket's subjects.
func kvWrite(bucket string) []string {
	return append(kvRead(bucket), fmt.Sprintf("$KV.%s.>", bucket))
}

// kvWatch adds the consumer calls a watcher or a key listing by watch needs.
func kvWatch(bucket string) []string {
	return append(kvRead(bucket), consumerCalls("KV_"+bucket)...)
}

// consumerCalls are the calls that create, inspect and delete a consumer of a stream.
func consumerCalls(stream string) []string {
	return []string{
		fmt.Sprintf("$JS.API.CONSUMER.CREATE.%s", stream),
		fmt.Sprintf("$JS.API.CONSUMER.CREATE.%s.>", stream),
		fmt.Sprintf("$JS.API.CONSUMER.DELETE.%s.>", stream),
		fmt.Sprintf("$JS.API.CONSUMER.INFO.%s.>", stream),
		fmt.Sprintf("$JS.FC.%s.>", stream),
	}
}

// objectRead reads a bucket's objects: stream info, a consumer over the chunks, direct get, and the
// last-message lookup the Go object store makes of an object's meta record (of the crew's own
// object stream only).
func objectRead(bucket string) []string {
	s := "OBJ_" + bucket
	return append([]string{
		fmt.Sprintf(jsStreamInfo, s),
		fmt.Sprintf(jsStreamMsgGet, s),
		fmt.Sprintf("$JS.API.DIRECT.GET.%s", s),
		fmt.Sprintf("$JS.API.DIRECT.GET.%s.>", s),
	}, consumerCalls(s)...)
}

// objectWrite adds chunk and meta publishes, and the purge that removes an object's chunks.
func objectWrite(bucket string) []string {
	return append(objectRead(bucket),
		fmt.Sprintf("$O.%s.C.*", bucket),
		fmt.Sprintf("$O.%s.M.*", bucket),
		fmt.Sprintf("$JS.API.STREAM.PURGE.OBJ_%s", bucket))
}

// objectErase reads a bucket's objects and removes them: the meta record that marks an object deleted and the
// purge of its chunks.
func objectErase(bucket string) []string {
	return append(objectRead(bucket),
		fmt.Sprintf("$O.%s.M.*", bucket),
		fmt.Sprintf("$JS.API.STREAM.PURGE.OBJ_%s", bucket))
}

// pullFrom is the fetch of a pull consumer of the stream: the gateway reads a thread back with one.
func pullFrom(stream string) []string {
	return []string{fmt.Sprintf("$JS.API.CONSUMER.MSG.NEXT.%s.*", stream)}
}

// streamConsume reads a stream by an ordered or bound consumer, and acknowledges.
func streamConsume(stream string) []string {
	return append([]string{
		fmt.Sprintf(jsStreamInfo, stream),
		fmt.Sprintf("$JS.ACK.%s.>", stream),
	}, consumerCalls(stream)...)
}

// boundConsumer binds one durable consumer the operator created: inspect it, acknowledge on it.
func boundConsumer(stream, consumer string) []string {
	return []string{
		fmt.Sprintf(jsConsumerInfo, stream, consumer),
		fmt.Sprintf("$JS.ACK.%s.%s.>", stream, consumer),
	}
}

// RequestSubject is the one subject the crew's door publishes requests to and the request consumer filters on.
// The request stream captures kubemoot.request.<ns>.<crew>.> (see natsaccounts.CrewStreams for why a wildcard).
func (i Identity) RequestSubject() string {
	return fmt.Sprintf("kubemoot.request.%s.%s.q", i.Namespace, i.Crew)
}

// RecruitSubject is the one subject the crew's door publishes its requests for help to. The recruit stream
// captures kubemoot.recruit.<ns>.<crew>.> and not a literal subject, for the reason RequestSubject gives.
func (i Identity) RecruitSubject() string {
	return fmt.Sprintf("kubemoot.recruit.%s.%s.q", i.Namespace, i.Crew)
}

func (i Identity) isCoordinator() bool { return i.Role == "coordinator" }

func (i Identity) lifecyclePublish() string {
	return fmt.Sprintf("kubemoot.lifecycle.%s.%s.*.%s", i.Namespace, i.Crew, i.Agent)
}

func (i Identity) lifecycleWildcard() string {
	return fmt.Sprintf("kubemoot.lifecycle.%s.%s.>", i.Namespace, i.Crew)
}

// chatSubject is where the agent-runtime publishes a direct chat exchange: the agent's name with its
// hyphens replaced by underscores (CrewScope.chatSubject, the ChatEvent contract).
func (i Identity) chatSubject() string {
	return fmt.Sprintf("kubemoot.chat.%s.%s", i.Namespace, strings.ReplaceAll(i.Agent, "-", "_"))
}

// The onboarding subjects the agent-runtime uses: it announces progress and indexed docs, and hears
// the operator's deployed events.
const (
	// OnboardingDeployed is the operator's deployed event: a subject shared by every crew's agents, so
	// a plain subscription on it hears only what the namespace's account carries.
	OnboardingDeployed    = "kubemoot.operator.onboarding.deployed"
	onboardingProgress    = "kubemoot.operator.onboarding.progress"
	onboardingDocsIndexed = "kubemoot.operator.onboarding.docs-indexed"
)

// agentPermissions is the agent-runtime: the crew's discussion, its memory, state, conversations,
// latency and workspace, and, for a coordinator, the request queue, the decision log and the leases.
func (i Identity) agentPermissions() Permissions {
	pub := []string{
		i.DiscussWildcard(),
		i.lifecyclePublish(),
		fmt.Sprintf("kubemoot.artifacts.%s.%s.*", i.Namespace, i.Crew),
		i.chatSubject(),
		onboardingProgress, onboardingDocsIndexed,
		// The model lifecycle request: one subject per model server.
		bus.ModelLifecycleSubjectPrefix + "*",
		// The heartbeat: this agent's key only.
		fmt.Sprintf("$KV.%s.%s", i.StateBucket(), i.HeartbeatKey()),
		fmt.Sprintf(jsStreamInfoKV, i.StateBucket()),
	}
	pub = append(pub, streamConsume(i.DiscussStream())...)
	for _, b := range []string{i.ConversationsBucket(), i.LatencyBucket()} {
		pub = append(pub, kvWrite(b)...)
	}
	pub = append(pub, kvRead(i.ResumesBucket())...)
	pub = append(pub, objectWrite(i.WorkspaceBucket())...)
	if i.isCoordinator() {
		pub = append(pub, i.coordinatorGrants()...)
	}
	sub := []string{i.inbox(ComponentAgent), i.DiscussWildcard(), OnboardingDeployed}
	if i.isCoordinator() {
		// The coordinator hears the specialists' waking and ready signals, published outside the
		// discussion stream (see DiscussionOrchestrator.subscribeAll).
		sub = append(sub, i.lifecycleWildcard())
	}
	return Permissions{Publish: dedupe(pub), Subscribe: sub}
}

// coordinatorGrants are what only a crew's coordinator needs: the request queue the door fills (a pull consumer
// the operator made, fetched and acknowledged by name), its decision log, and the thread leases.
func (i Identity) coordinatorGrants() []string {
	req, log := i.RequestStream(), i.CoordinatorStream()
	g := []string{
		fmt.Sprintf("kubemoot.coordinator.%s.%s.*", i.Namespace, i.Crew),
		fmt.Sprintf(jsStreamInfo, req),
		fmt.Sprintf(jsConsumerInfo, req, i.RequestConsumer()),
		fmt.Sprintf("$JS.API.CONSUMER.MSG.NEXT.%s.%s", req, i.RequestConsumer()),
		fmt.Sprintf("$JS.ACK.%s.%s.>", req, i.RequestConsumer()),
		fmt.Sprintf(jsStreamInfo, log),
	}
	g = append(g, consumerCalls(log)...)
	g = append(g, fmt.Sprintf("$JS.ACK.%s.>", log))
	return append(g, kvWrite(i.LeasesBucket())...)
}

// sidecarPermissions is the Moot Mesh sidecar: it signals on the crew's discussion, announces
// itself, writes its heartbeat, binds the consumer the operator made for it, and spills tool results
// into the crew's workspace. It creates nothing.
func (i Identity) sidecarPermissions() Permissions {
	pub := slices.Concat([]string{
		i.DiscussWildcard(),
		i.lifecyclePublish(),
		bus.ModelLifecycleSubjectPrefix + "*",
		fmt.Sprintf("kubemoot.artifacts.%s.%s.*", i.Namespace, i.Crew),
		fmt.Sprintf("$KV.%s.%s", i.StateBucket(), i.HeartbeatKey()),
		fmt.Sprintf(jsStreamInfoKV, i.StateBucket()),
		fmt.Sprintf(jsStreamInfo, i.DiscussStream()),
	}, boundConsumer(i.DiscussStream(), i.ConsumerName()), objectWrite(i.WorkspaceBucket()))
	return Permissions{Publish: dedupe(pub), Subscribe: []string{i.inbox(ComponentSidecar), i.DiscussWildcard()}}
}

// materializerPermissions: the code sandbox's sidecar follows the crew's artifact notices and reads
// the crew's workspace. It writes nothing and holds no KV.
func (i Identity) materializerPermissions() Permissions {
	return Permissions{
		Publish:   objectRead(i.WorkspaceBucket()),
		Subscribe: []string{i.inbox(ComponentMaterializer), fmt.Sprintf("kubemoot.artifacts.%s.%s.>", i.Namespace, i.Crew)},
	}
}

// doorCrewPublish is what a Moot's door may publish for one crew: the only user that may publish the
// crew's request subject, which closes the forged thread start, and the one that publishes its recruit subject,
// which closes a forged request for help. It reads the discussion and the decision
// log (by ordered and pull consumers), publishes a thread's control messages (stop, pause, resume), owns
// the conversations, reads the crew's state, memory and fitness artifacts, and erases what a deleted
// conversation or person left: queued requests, a thread's messages, memory keys, scheduled wake-ups and
// workspace objects.
func (i Identity) doorCrewPublish() []string {
	req, discuss, log := i.RequestStream(), i.DiscussStream(), i.CoordinatorStream()
	pub := slices.Concat([]string{
		i.RequestSubject(),
		i.RecruitSubject(),
		i.DiscussWildcard(),
		fmt.Sprintf(jsStreamInfo, req),
		fmt.Sprintf(jsStreamMsgGet, req),
		fmt.Sprintf("$JS.API.STREAM.MSG.DELETE.%s", req),
		fmt.Sprintf(jsConsumerInfo, req, i.RequestConsumer()),
		fmt.Sprintf(jsStreamMsgGet, discuss),
		fmt.Sprintf("$JS.API.STREAM.PURGE.%s", discuss),
		fmt.Sprintf("$JS.API.STREAM.PURGE.%s", log),
	}, streamConsume(discuss), streamConsume(log), pullFrom(discuss), pullFrom(log),
		kvWatch(i.ConversationsBucket()), kvWrite(i.ConversationsBucket()),
		kvWatch(bus.ConversationOwnersBucket), kvWrite(bus.ConversationOwnersBucket),
		kvWatch(i.ScheduledBucket()), kvWrite(i.ScheduledBucket()),
		kvWatch(i.StateBucket()), objectErase(i.WorkspaceBucket()), objectRead(i.FitnessBucket()))
	return dedupe(pub)
}

// DoorInboxPrefix is the reply-subject prefix of a Moot's door. A crew name is a DNS label and holds no
// underscore, so the prefix cannot overlap any crew's.
const DoorInboxPrefix = "_INBOX._moot._door"

// DoorPermissions is the Moot's door: the one gateway that serves every crew of a namespace. It holds the
// profile for each of the namespace's crews named, and nothing beyond them: the grants
// of a crew's door name that crew's assets, so a crew that is not listed is not reachable, and a user minted
// for a changed crew list is a different user (the credential is re-minted when the list changes). The
// conversation owner records are one bucket for the namespace, in every crew's profile.
func DoorPermissions(namespace string, crews []string) Permissions {
	var pub []string
	for _, crew := range crews {
		pub = append(pub, Identity{Namespace: namespace, Crew: crew}.doorCrewPublish()...)
	}
	pub = append(pub, kvWatch(bus.ConversationOwnersBucket)...)
	pub = append(pub, kvWrite(bus.ConversationOwnersBucket)...)
	return Permissions{Publish: dedupe(pub), Subscribe: []string{DoorInboxPrefix + ".>"}}
}

// schedulingPermissions is the scheduling MCP server: the crew's scheduled wake-ups, nothing else.
func (i Identity) schedulingPermissions() Permissions {
	pub := slices.Concat(kvWatch(i.ScheduledBucket()), kvWrite(i.ScheduledBucket()))
	return Permissions{Publish: dedupe(pub), Subscribe: []string{i.inbox(ComponentScheduling)}}
}

// workspaceReadPermissions is the workspace MCP server and its materializer: the crew's workspace,
// read only, and the notices of new artifacts.
func (i Identity) workspaceReadPermissions() Permissions {
	return Permissions{
		Publish: objectRead(i.WorkspaceBucket()),
		Subscribe: []string{i.inbox(ComponentWorkspace),
			fmt.Sprintf("kubemoot.artifacts.%s.%s.>", i.Namespace, i.Crew)},
	}
}

// fitnessPermissions is a CrewFitness run's Job: it reads the crew's workspace and writes its
// fitness artifacts.
func (i Identity) fitnessPermissions() Permissions {
	pub := append(objectRead(i.WorkspaceBucket()), objectWrite(i.FitnessBucket())...)
	return Permissions{Publish: dedupe(pub), Subscribe: []string{i.inbox(ComponentFitness)}}
}

// IndexerPermissions is an indexing Job's user: read of the one bucket the RAGSource names.
func IndexerPermissions(crew, bucket string) Permissions {
	id := Identity{Crew: crew}
	return Permissions{Publish: kvWatch(bucket), Subscribe: []string{id.inbox(ComponentIndexer)}}
}

// ProvenanceStream returns the stream a JetStream acknowledgement reply names, and whether the reply
// is a well-formed one. The server writes it by position: "$JS.ACK.<stream>.<consumer>.<delivered>.
// <streamSeq>.<consumerSeq>.<timestamp>.<pending>" (9 tokens), or with a domain and an account hash
// in front and a trailing token (12 tokens). The stream is read by position, never searched for: a
// consumer's name is chosen by whoever creates it, so a search could be satisfied by a name.
func ProvenanceStream(reply string) (stream string, ok bool) {
	tokens := strings.Split(reply, ".")
	if len(tokens) < 2 || tokens[0] != "$JS" || tokens[1] != "ACK" {
		return "", false
	}
	switch len(tokens) {
	case ackTokensV1:
		return tokens[2], tokens[2] != ""
	case ackTokensV2:
		return tokens[4], tokens[4] != ""
	}
	return "", false
}

const (
	ackTokensV1 = 9
	ackTokensV2 = 12
)

// ProvenanceOK reports whether a message delivered to a consumer of ownStream, with the given
// reply subject, came from that stream. A push consumer's delivery carries the ack reply of the
// stream it reads, so a message another crew's stream aimed at this subscription names the other
// stream and is dropped. A reply that is not a well-formed ack is dropped too.
func ProvenanceOK(reply, ownStream string) bool {
	stream, ok := ProvenanceStream(reply)
	return ok && stream == ownStream
}

// CoreReplyOK reports whether a message on a plain subscription may be trusted: it must carry no
// JetStream ack reply. A core subscription never legitimately receives one, so one means a
// consumer of some stream was aimed at it.
func CoreReplyOK(reply string) bool {
	return !strings.HasPrefix(reply, "$JS.ACK.")
}

func dedupe(in []string) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

// BreakGlassPermissions is the credential of a person troubleshooting one namespace's account. It
// is the only user that sees more than one crew's assets, it lives for minutes, and it is minted on
// request and audited. Read-only (the default) lists and reads every stream, bucket and object store
// of the account by info, listing and message get, and changes nothing: it holds no publish onto a KV or
// object subject, no administration of a stream, and no consumer creation (a consumer's delivery
// subject is not checked against the creator's permissions, so even a reader that could create one
// could place messages on another subject). Reading an object store's chunks needs a consumer, so it
// needs a write credential. With write it may publish anywhere in the account.
func BreakGlassPermissions(write bool) Permissions {
	if write {
		return Permissions{Publish: []string{">"}, Subscribe: []string{">"}}
	}
	return Permissions{
		Publish: []string{
			"$JS.API.INFO",
			"$JS.API.STREAM.NAMES", "$JS.API.STREAM.LIST",
			"$JS.API.STREAM.INFO.*", "$JS.API.STREAM.MSG.GET.*",
			"$JS.API.DIRECT.GET.>",
			"$JS.API.CONSUMER.NAMES.*", "$JS.API.CONSUMER.LIST.*", "$JS.API.CONSUMER.INFO.*.*",
		},
		Subscribe: []string{">"},
	}
}

// MootStoreInboxPrefix is the reply-subject prefix of a Moot's store. A crew name is a DNS label and
// holds no underscore.
const MootStoreInboxPrefix = "_INBOX._moot._store"

// MootStorePermissions is the Moot store's user: it reads and writes the store's buckets, publishes to
// its streams and reads them back with consumers, and purges the turns stream. It creates no stream
// and no bucket (the operator made them all, see natsaccounts.EnsureMootStoreAssets) and names only
// the crews it is minted for, so the credential is re-minted when the crew list changes.
func MootStorePermissions(crews []string) Permissions {
	pub := make([]string, 0, 64)
	for _, kind := range bus.MootStoreKVKinds {
		pub = append(pub, kvWatch(bus.MootStoreName(bus.MootStorePrefix, kind))...)
		pub = append(pub, kvWrite(bus.MootStoreName(bus.MootStorePrefix, kind))...)
	}
	for _, kind := range []string{"turns", "audit"} {
		pub = append(pub, bus.MootStoreSubject(kind), "$JS.API.STREAM.INFO."+bus.MootStoreStream(kind))
		pub = append(pub, streamConsume(bus.MootStoreStream(kind))...)
		pub = append(pub, pullFrom(bus.MootStoreStream(kind))...)
	}
	pub = append(pub, "$JS.API.STREAM.PURGE."+bus.MootStoreStream("turns"))
	for _, crew := range crews {
		bucket := bus.MootStoreName(bus.MootStorePrefix, "cfact", crew)
		fit := bus.MootStoreName(bus.MootStorePrefix, "fit", crew)
		pub = append(pub, kvWatch(bucket)...)
		pub = append(pub, kvWrite(bucket)...)
		pub = append(pub, bus.MootStorePrefix+".fit."+crew+".>", "$JS.API.STREAM.INFO."+fit)
		pub = append(pub, streamConsume(fit)...)
		pub = append(pub, pullFrom(fit)...)
	}
	return Permissions{Publish: dedupe(pub), Subscribe: []string{MootStoreInboxPrefix + ".>"}}
}
