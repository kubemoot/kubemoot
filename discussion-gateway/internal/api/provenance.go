package api

import (
	"github.com/nats-io/nats.go/jetstream"

	"github.com/kubemoot/kubemoot/operator/pkg/mesh"
)

// fromOwnStream reports whether a message the gateway pulled came from the crew's own stream. A
// consumer is made by whoever may create one on a stream of its own, and the server does not check
// where it delivers: another crew's consumer can be aimed at a subject the gateway listens on. What
// it delivers carries the acknowledgement reply of the other stream, so a message whose reply names
// any stream but the crew's own is dropped.
func fromOwnStream(msg jetstream.Msg, stream string) bool {
	if mesh.ProvenanceOK(msg.Reply(), stream) {
		return true
	}
	streamLog.Info("Dropped a message that did not come from the crew's own stream",
		"stream", stream, "subject", msg.Subject(), "reply", msg.Reply())
	return false
}
