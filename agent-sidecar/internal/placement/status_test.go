package placement

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"testing"
	"time"
)

var planRouteForT = fmt.Sprintf(routePlan, "t")

func planOf() PlanRequest {
	return PlanRequest{Crew: "c", Agent: "a", ThreadID: "t", Models: []string{"m"}}
}

// calls runs each route the client sends a body to, so a status test covers them all.
var calls = map[string]struct {
	route string
	call  func(context.Context, *Client) error
}{
	"plan":    {planRouteForT, func(ctx context.Context, c *Client) error { return c.Plan(ctx, planOf()) }},
	"release": {routeRelease, func(ctx context.Context, c *Client) error { return c.Release(ctx, Release{Ticket: "tk"}) }},
	"report":  {routeOutcomes, func(ctx context.Context, c *Client) error { return c.Report(ctx, Outcome{Namespace: "ns"}) }},
}

func TestAFailedCallNamesItsRouteAndStatus(t *testing.T) {
	for name, tc := range calls {
		for _, status := range []int{http.StatusBadRequest, http.StatusConflict, http.StatusServiceUnavailable} {
			c := looseService(t, func(w http.ResponseWriter, _ *http.Request) {
				writeJSON(w, status, refusal("bad_request", "no"))
			})
			var call *ErrCall
			if err := tc.call(context.Background(), c); !errors.As(err, &call) || call.Route != tc.route || call.Status != status {
				t.Errorf("%s %d: %+v", name, status, call)
			}
		}
	}
}

func TestEveryRouteOfTheClientAnswersInTheContractsSuccessStatus(t *testing.T) {
	for name, tc := range calls {
		status := http.StatusNoContent
		if name == "plan" {
			status = http.StatusAccepted
		}
		c := service(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) })
		if err := tc.call(context.Background(), c); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestACallToAServiceThatNeverAnswersEndsOnTheCallersDeadline(t *testing.T) {
	for name, tc := range calls {
		c := looseService(t, func(_ http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body) // the server notices a gone caller once the body is read
			<-r.Context().Done()
		})
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		err := tc.call(ctx, c)
		cancel()
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
