package modeldoor

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kubemoot/kubemoot/agent-sidecar/internal/obs"
	"github.com/kubemoot/kubemoot/agent-sidecar/internal/placement"
	"github.com/kubemoot/kubemoot/agent-sidecar/internal/turn"
)

const (
	budgetNamespace = "moot-ns"
	budgetBody      = `{"model":"default","messages":[]}`
)

// Report implements placement.Reporter for the fake: the usage of a call that held no ticket.
func (f *fakePlacer) Report(_ context.Context, o placement.Outcome) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.outcomes = append(f.outcomes, o)
	return f.reportErr
}

func (f *fakePlacer) reported() []placement.Outcome {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]placement.Outcome(nil), f.outcomes...)
}

func (f *fakePlacer) waitReported(t *testing.T) []placement.Outcome {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && len(f.reported()) < 1 {
		time.Sleep(5 * time.Millisecond)
	}
	return f.reported()
}

func budgetDoor(t *testing.T, placer *fakePlacer, metrics *obs.Metrics) *httptest.Server {
	t.Helper()
	up := httptest.NewServer(jsonUpstream(new(map[string]any)))
	t.Cleanup(up.Close)
	placer.endpoint = up.URL
	door := httptest.NewServer(New(Config{Namespace: budgetNamespace, Crew: "c", Agent: "a", Phase: "EVALUATING",
		Aliases: map[string][]string{aliasDefault: {realModel}}}, placer, turn.NewRegistry(), metrics))
	t.Cleanup(door.Close)
	return door
}

func TestABudgetRefusalIsAClearAnswerNotAWaitOrAnOutage(t *testing.T) {
	placer := &fakePlacer{err: &placement.ErrBudgetExhausted{Dimension: placement.DimensionTokens, Used: 1000,
		Limit: 1000, ResetsAt: "2026-12-14T18:00:00Z"}}
	door := budgetDoor(t, placer, nil)

	resp := post(t, door.URL, "k", budgetBody)
	defer func() { _ = resp.Body.Close() }()

	var body struct {
		Error struct{ Code, Message string } `json:"error"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&body)
	if resp.StatusCode != http.StatusTooManyRequests || body.Error.Code != "kubemoot_budget_exhausted" {
		t.Fatalf("status %d body %+v", resp.StatusCode, body)
	}
	for _, want := range []string{"1000 of 1000", "2026-12-14T18:00:00Z", "No model call was made", "token budget"} {
		if !strings.Contains(body.Error.Message, want) {
			t.Errorf("the answer %q must say %q", body.Error.Message, want)
		}
	}
	if len(placer.asked) != 1 {
		t.Errorf("a refusal is not retried: asked %d times", len(placer.asked))
	}
	if got := resp.Header.Get("x-should-retry"); got != "false" {
		t.Errorf("x-should-retry = %q, want false so the SDKs do not retry a spent budget", got)
	}
}

func TestARetryAfterIsTheWholeSecondsToTheReset(t *testing.T) {
	now := time.Date(2026, 12, 14, 17, 0, 0, 0, time.UTC)
	for name, c := range map[string]struct{ resets, want string }{
		"an hour ahead":    {"2026-12-14T18:00:00Z", "3600"},
		"a part second up": {"2026-12-14T17:00:00.5Z", "1"},
		"already past":     {"2026-12-14T16:00:00Z", ""},
		"no reset time":    {"", ""},
		"unreadable":       {"soon", ""},
	} {
		if got := retryAfter(c.resets, now); got != c.want {
			t.Errorf("%s: retryAfter(%q) = %q, want %q", name, c.resets, got, c.want)
		}
	}
}

func TestABudgetRefusalCarriesRetryAfterWhenTheResetIsAhead(t *testing.T) {
	reset := time.Now().Add(2 * time.Hour).UTC().Format(time.RFC3339)
	placer := &fakePlacer{err: &placement.ErrBudgetExhausted{Dimension: placement.DimensionTokens, Used: 1,
		Limit: 1, ResetsAt: reset}}
	door := budgetDoor(t, placer, nil)

	resp := post(t, door.URL, "k", budgetBody)
	defer func() { _ = resp.Body.Close() }()

	secs, err := strconv.Atoi(resp.Header.Get("Retry-After"))
	if err != nil || secs < 7000 || secs > 7200 {
		t.Errorf("Retry-After = %q, want about 7200 seconds", resp.Header.Get("Retry-After"))
	}
}

func TestTheReleaseNamesTheNamespaceAndCarriesTheUsage(t *testing.T) {
	placer := &fakePlacer{}
	door := budgetDoor(t, placer, nil)

	resp := post(t, door.URL, "k", budgetBody)
	_ = resp.Body.Close()
	placer.waitReleased(t)

	got := placer.reports[0]
	if got.Namespace != budgetNamespace || got.PromptTokens != 7 || got.CompletionTokens != 2 || !got.OK {
		t.Fatalf("release %+v", got)
	}
}

func TestACallThatHeldNoTicketStillReportsItsUsageAfterwards(t *testing.T) {
	placer := &fakePlacer{degraded: true}
	door := budgetDoor(t, placer, nil)

	resp := post(t, door.URL, "k", budgetBody)
	_ = resp.Body.Close()

	out := placer.waitReported(t)
	if len(out) != 1 || out[0].Namespace != budgetNamespace || out[0].PromptTokens != 7 || out[0].CompletionTokens != 2 {
		t.Fatalf("outcomes %+v", out)
	}
	if len(placer.releasedTickets()) != 0 {
		t.Error("there was no ticket to release")
	}
}

func TestALostReportIsCountedAndNeverFailsTheCall(t *testing.T) {
	placer := &fakePlacer{degraded: true, reportErr: errors.New("connection refused")}
	metrics := obs.New(obs.Labels{Namespace: budgetNamespace, Crew: "c", Agent: "a"}, "")
	door := budgetDoor(t, placer, metrics)

	resp := post(t, door.URL, "k", budgetBody)
	_ = resp.Body.Close()
	placer.waitReported(t)

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("the call itself went through: %d", resp.StatusCode)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && lostCount(scrape(t, metrics)) != "1" {
		time.Sleep(5 * time.Millisecond)
	}
	if got := lostCount(scrape(t, metrics)); got != "1" {
		t.Fatalf("the lost report is counted %q times, want 1", got)
	}
}

// lostCount is the value of the lost-reports series in a scrape.
func lostCount(scraped string) string {
	for _, line := range strings.Split(scraped, "\n") {
		if strings.HasPrefix(line, "kubemoot_sidecar_usage_reports_lost_total{") {
			return line[strings.LastIndex(line, " ")+1:]
		}
	}
	return ""
}

func scrape(t *testing.T, m *obs.Metrics) string {
	t.Helper()
	rec := httptest.NewRecorder()
	m.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	return rec.Body.String()
}
