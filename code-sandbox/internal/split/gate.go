package split

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"
)

// maxWaiting is the most calls that wait for their turn.
const maxWaiting = 8

var errBusy = errors.New("the sandbox runs one program at a time and too many calls are waiting; try again")

// gate lets one call through at a time and bounds how many wait.
type gate struct {
	slot    chan struct{}
	waiting atomic.Int32
}

func newGate() *gate { return &gate{slot: make(chan struct{}, 1)} }

// enter waits for the turn and returns the function that gives it up. It fails at once when too many
// wait, and when the turn does not come before ctx ends or limit passes (the safety net).
func (g *gate) enter(ctx context.Context, limit time.Duration) (func(), error) {
	leave := func() { <-g.slot }
	select {
	case g.slot <- struct{}{}:
		return leave, nil
	default:
	}
	defer g.waiting.Add(-1)
	if g.waiting.Add(1) > maxWaiting {
		return nil, errBusy
	}
	timer := time.NewTimer(limit)
	defer timer.Stop()
	select {
	case g.slot <- struct{}{}:
		return leave, nil
	case <-ctx.Done():
		return nil, fmt.Errorf("the call ended while it waited for another program to finish: %w", ctx.Err())
	case <-timer.C:
		return nil, fmt.Errorf("the sandbox was still running another program after %s; "+
			"this one was not run, try again", limit)
	}
}
