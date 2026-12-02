/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package mesh

import "fmt"

// The components that hold a NATS user of their own (SPIKE S1).
const (
	ComponentAgent        = "agent"
	ComponentSidecar      = "sidecar"
	ComponentMaterializer = "materializer"
)

// CrewPermissions returns what one component of the agent needs on the bus in the per-crew
// layout: every JetStream API subject names one of the crew's own streams, so a grant cannot
// reach another crew's asset, and no grant covers "$JS.API.>", the stream and consumer listings,
// stream creation or update, or "_INBOX.>".
func (i Identity) CrewPermissions(component string) Permissions {
	switch component {
	case ComponentAgent:
		return i.agentPermissions()
	case ComponentSidecar:
		return i.sidecarPermissions()
	case ComponentMaterializer:
		return i.materializerPermissions()
	}
	return Permissions{}
}

func (i Identity) inbox(component string) string { return i.InboxPrefix(component) + ".>" }

func (i Identity) kvReadWrite(bucket string) []string {
	return []string{
		fmt.Sprintf("$KV.%s.>", bucket),
		fmt.Sprintf("$JS.API.STREAM.INFO.KV_%s", bucket),
		fmt.Sprintf("$JS.API.DIRECT.GET.KV_%s", bucket),
		fmt.Sprintf("$JS.API.DIRECT.GET.KV_%s.>", bucket),
	}
}

func (i Identity) streamConsume(stream string) []string {
	return []string{
		fmt.Sprintf("$JS.API.STREAM.INFO.%s", stream),
		fmt.Sprintf("$JS.API.CONSUMER.CREATE.%s", stream),
		fmt.Sprintf("$JS.API.CONSUMER.CREATE.%s.>", stream),
		fmt.Sprintf("$JS.API.CONSUMER.DELETE.%s.>", stream),
		fmt.Sprintf("$JS.API.CONSUMER.INFO.%s.>", stream),
		fmt.Sprintf("$JS.ACK.%s.>", stream),
		fmt.Sprintf("$JS.FC.%s.>", stream),
	}
}

func (i Identity) objectReadWrite(bucket string) []string {
	return []string{
		fmt.Sprintf("$O.%s.C.*", bucket),
		fmt.Sprintf("$O.%s.M.*", bucket),
		fmt.Sprintf("$JS.API.STREAM.INFO.OBJ_%s", bucket),
		fmt.Sprintf("$JS.API.CONSUMER.CREATE.OBJ_%s", bucket),
		fmt.Sprintf("$JS.API.CONSUMER.CREATE.OBJ_%s.>", bucket),
		fmt.Sprintf("$JS.API.CONSUMER.DELETE.OBJ_%s.>", bucket),
		fmt.Sprintf("$JS.API.CONSUMER.INFO.OBJ_%s.>", bucket),
		fmt.Sprintf("$JS.API.DIRECT.GET.OBJ_%s", bucket),
		fmt.Sprintf("$JS.API.DIRECT.GET.OBJ_%s.>", bucket),
	}
}

func (i Identity) agentPermissions() Permissions {
	pub := []string{
		i.DiscussWildcard(),
		fmt.Sprintf("kubemoot.lifecycle.%s.%s.*.%s", i.Namespace, i.Crew, i.Agent),
		fmt.Sprintf("kubemoot.artifacts.%s.%s.*", i.Namespace, i.Crew),
	}
	pub = append(pub, i.kvReadWrite(i.CrewMemoryBucket())...)
	pub = append(pub, i.streamConsume(i.CrewDiscussStream())...)
	pub = append(pub, i.objectReadWrite(i.CrewWorkspaceBucket())...)
	pub = append(pub, fmt.Sprintf("$KV.%s.%s", i.CrewStateBucket(), i.HeartbeatKey()),
		fmt.Sprintf("$JS.API.STREAM.INFO.KV_%s", i.CrewStateBucket()))
	return Permissions{Publish: pub, Subscribe: []string{i.inbox(ComponentAgent), i.DiscussWildcard()}}
}

func (i Identity) sidecarPermissions() Permissions {
	pub := []string{
		i.DiscussWildcard(),
		fmt.Sprintf("kubemoot.lifecycle.%s.%s.*.%s", i.Namespace, i.Crew, i.Agent),
		fmt.Sprintf("$KV.%s.%s", i.CrewStateBucket(), i.HeartbeatKey()),
		fmt.Sprintf("$JS.API.STREAM.INFO.KV_%s", i.CrewStateBucket()),
		fmt.Sprintf("$JS.ACK.%s.%s.>", i.CrewDiscussStream(), i.ConsumerName()),
		fmt.Sprintf("$JS.API.CONSUMER.INFO.%s.%s", i.CrewDiscussStream(), i.ConsumerName()),
	}
	// The workspace: spilling tool results and reading a thread's objects (today's PermissionsFor
	// grants, narrowed to the crew's own bucket and without STREAM.CREATE).
	pub = append(pub, i.objectReadWrite(i.CrewWorkspaceBucket())...)
	return Permissions{Publish: pub, Subscribe: []string{i.inbox(ComponentSidecar), i.DiscussWildcard()}}
}

// materializerPermissions: it follows the crew's artifact notices and reads its workspace; it
// writes nothing and holds no KV.
func (i Identity) materializerPermissions() Permissions {
	b := i.CrewWorkspaceBucket()
	return Permissions{
		Publish: []string{
			fmt.Sprintf("$JS.API.STREAM.INFO.OBJ_%s", b),
			fmt.Sprintf("$JS.API.CONSUMER.CREATE.OBJ_%s", b),
			fmt.Sprintf("$JS.API.CONSUMER.CREATE.OBJ_%s.>", b),
			fmt.Sprintf("$JS.API.CONSUMER.DELETE.OBJ_%s.>", b),
			fmt.Sprintf("$JS.API.CONSUMER.INFO.OBJ_%s.>", b),
			fmt.Sprintf("$JS.API.DIRECT.GET.OBJ_%s", b),
			fmt.Sprintf("$JS.API.DIRECT.GET.OBJ_%s.>", b),
		},
		Subscribe: []string{i.inbox(ComponentMaterializer), fmt.Sprintf("kubemoot.artifacts.%s.%s.>", i.Namespace, i.Crew)},
	}
}
