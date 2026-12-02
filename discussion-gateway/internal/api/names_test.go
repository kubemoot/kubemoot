package api

import "github.com/kubemoot/kubemoot/discussion-gateway/internal/crewscope"

// testScope is the crew the tests run: crew pilot in namespace ns. Its assets are its own, named
// as the operator names them.
var testScope = crewscope.Scope{Namespace: "ns", Crew: pilotCrew}

var (
	streamName          = testScope.DiscussStream()
	requestStream       = testScope.RequestStream()
	coordinatorStream   = testScope.CoordinatorStream()
	conversationsBucket = testScope.ConversationsBucket()
	ownersBucket        = testScope.OwnersBucket()
	scheduledBucket     = testScope.ScheduledBucket()
	agentStateBucket    = testScope.StateBucket()
	workspaceBucket     = testScope.WorkspaceBucket()
	memoryBucket        = testScope.MemoryBucket()
)
