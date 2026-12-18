package bus

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	kbus "github.com/kubemoot/kubemoot/operator/pkg/bus"

	"github.com/kubemoot/kubemoot/agent-sidecar/internal/placement"
)

type failingPlanner struct{ err error }

func (f failingPlanner) Plan(context.Context, placement.PlanRequest) error { return f.err }

func planLog(t *testing.T, err error) string {
	t.Helper()
	var out bytes.Buffer
	r := &Runner{Planner: failingPlanner{err}, Aliases: map[string][]string{"default": {"m"}},
		Log: slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelWarn}))}
	r.plan(context.Background(), kbus.DiscussionMessage{ThreadID: "t1"})
	return out.String()
}

func TestAFailedPlanIsLoggedAtWarnWithTheRouteAndTheStatus(t *testing.T) {
	// the logger here takes Warn and above, so a Debug line would leave this empty
	got := planLog(t, &placement.ErrUnavailable{Err: &placement.ErrCall{Method: "POST", Route: "/placement/v1/threads/t1/plan", Status: 503}})
	for _, want := range []string{"level=WARN", "placement plan not made", "route=/placement/v1/threads/t1/plan", "status=503", "thread=t1"} {
		if !strings.Contains(got, want) {
			t.Errorf("the log %q lacks %q", got, want)
		}
	}
}

func TestAPlanThatNeverReachedTheServiceIsLoggedAtWarnToo(t *testing.T) {
	got := planLog(t, errors.New("connection refused"))
	if !strings.Contains(got, "level=WARN") || !strings.Contains(got, "connection refused") {
		t.Errorf("the log %q", got)
	}
}
