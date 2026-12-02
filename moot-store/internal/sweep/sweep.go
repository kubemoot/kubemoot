// Package sweep runs the store's Sweep on a schedule. A backend with soft
// retention (NATS KV has no per-record time to live) needs it for correctness,
// one with hard deletion (PostgreSQL) for physical removal and the tidy-up of
// records that expired unread. The interval is a safety net: reads never
// return an expired record whether or not a sweep has run.
package sweep

import (
	"context"
	"log/slog"
	"time"

	"github.com/kubemoot/kubemoot/moot-store/internal/store"
)

// Sweeper is the part of a store the loop needs.
type Sweeper interface {
	Sweep(ctx context.Context) (store.SweepReport, error)
}

// Run sweeps once at start, then every interval, until ctx ends. A failed sweep
// is logged and the loop goes on: the next one retries.
func Run(ctx context.Context, s Sweeper, interval time.Duration, log *slog.Logger) {
	if interval <= 0 {
		return
	}
	once(ctx, s, log)
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			once(ctx, s, log)
		}
	}
}

func once(ctx context.Context, s Sweeper, log *slog.Logger) {
	rep, err := s.Sweep(ctx)
	if err != nil {
		log.Warn("sweep failed", "error", err.Error())
		return
	}
	log.Info("sweep done", "expired", rep.Expired, "repaired", rep.Repaired)
}
