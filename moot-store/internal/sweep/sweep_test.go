package sweep_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kubemoot/kubemoot/moot-store/internal/store"
	"github.com/kubemoot/kubemoot/moot-store/internal/sweep"
)

type counting struct {
	n   atomic.Int32
	err error
}

func (c *counting) Sweep(context.Context) (store.SweepReport, error) {
	c.n.Add(1)
	return store.SweepReport{Expired: 1}, c.err
}

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

func TestRunSweepsAtStartAndOnTheInterval(t *testing.T) {
	c := &counting{}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { sweep.Run(ctx, c, 5*time.Millisecond, quiet); close(done) }()
	deadline := time.After(5 * time.Second)
	for c.n.Load() < 3 {
		select {
		case <-deadline:
			t.Fatalf("only %d sweeps ran", c.n.Load())
		case <-time.After(time.Millisecond):
		}
	}
	cancel()
	<-done
}

func TestRunKeepsGoingAfterAFailure(t *testing.T) {
	c := &counting{err: errors.New("backend down")}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { sweep.Run(ctx, c, 5*time.Millisecond, quiet); close(done) }()
	for c.n.Load() < 2 {
		time.Sleep(time.Millisecond)
	}
	cancel()
	<-done
}

func TestRunWithNoIntervalDoesNothing(t *testing.T) {
	c := &counting{}
	sweep.Run(context.Background(), c, 0, quiet)
	if c.n.Load() != 0 {
		t.Fatal("a zero interval turns the schedule off")
	}
}
