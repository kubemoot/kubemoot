package materializer

import (
	"context"
	"log"

	"github.com/nats-io/nats.go"

	"github.com/kubemoot/kubemoot/operator/pkg/mesh"

	"github.com/kubemoot/kubemoot/workspace-access/internal/artifact"
)

// Follow subscribes to the crew's artifact notices and materializes each referenced object until
// the subscription is closed. A notice is a plain publish: one that carries a JetStream
// acknowledgement reply was delivered by a consumer somebody aimed at this subject, so it is
// dropped and never read.
func (m *Materializer) Follow(ctx context.Context, nc *nats.Conn, subject string) (*nats.Subscription, error) {
	return nc.Subscribe(subject, m.Handle(ctx))
}

// Handle is the handler of one notice.
func (m *Materializer) Handle(ctx context.Context) nats.MsgHandler {
	return func(msg *nats.Msg) {
		if !mesh.CoreReplyOK(msg.Reply) {
			log.Printf("dropped a notice on %s that was delivered by a stream consumer (reply %s)", msg.Subject, msg.Reply)
			return
		}
		ref, err := artifact.ParseMessage(string(msg.Data))
		if err != nil {
			// Not a reference (or malformed): this subject should only carry references, but
			// be tolerant and ignore anything else.
			return
		}
		path, err := m.Materialize(ctx, ref)
		if err != nil {
			log.Printf("materialize key=%s: %v", ref.Key, err)
			return
		}
		log.Printf("materialized key=%s bytes=%d -> %s", ref.Key, ref.Bytes, path)
	}
}
