package placement

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
)

// service is a fake placement service held to the contract: handler answers each path, and a route, request
// body, status or answer body the contract lacks fails the test.
func service(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	return looseService(t, conforming(t, loadContract(t), h))
}

// looseService is a fake that answers anything, for the answers a broken service gives: one the contract
// does not list.
func looseService(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return NewClient(srv.URL)
}

func decodeBody(r *http.Request, v any) { _ = json.NewDecoder(r.Body).Decode(v) }

// placed is the body the service answers a placed call with.
func placed(server, model, ticket string) map[string]any {
	return map[string]any{"server": server, "endpoint": "http://e", "model": model, "queued": false, "coldLoad": false,
		"evicted": []string{}, "ticket": map[string]any{"ticketId": ticket}, "decision": map[string]any{"reason": "warm"}}
}

// refusal is the 409 body the service answers a call it refuses with.
func refusal(code, reason string) map[string]string {
	return map[string]string{keyCode: code, keyReason: reason}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

const (
	aliasDefault = "default"
	gpuOne       = "gpu1"
	keyCode      = "code"
	keyReason    = "reason"
	keyKind      = "kind"
	aliasTriage  = "triage"
	modelBig     = "big"
	modelSmall   = "small"
)

var request = Request{Crew: "c", Agent: "a", ThreadID: "t", Alias: aliasDefault, Models: []string{"m"}, MayUnload: true}

func TestPlaceReturnsTheServicesPlacementAndSendsTheThread(t *testing.T) {
	var got placeBody
	c := service(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != routePlace || r.Method != http.MethodPost {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		_ = json.NewDecoder(r.Body).Decode(&got)
		writeJSON(w, 200, placed(gpuOne, "m", "tk"))
	})
	rep, err := c.Place(context.Background(), request, nil)
	if err != nil || rep.Ticket != "tk" || rep.Server != gpuOne || rep.Degraded || rep.Reason != "warm" {
		t.Fatalf("%+v %v", rep, err)
	}
	assertSentThreadAndModels(t, got)
}

func assertSentThreadAndModels(t *testing.T, got placeBody) {
	t.Helper()
	if got.ThreadID != "t" || len(got.Models) != 1 || got.Models[0].Name != "m" {
		t.Errorf("the request must carry the thread and the models as the service reads them: %+v", got)
	}
}

func TestANoFitCarriesItsKind(t *testing.T) {
	for name, tc := range map[string]struct {
		body map[string]string
		want string
	}{
		"a kind field":          {map[string]string{keyCode: codeNoFit, keyReason: "x", keyKind: KindModelTooLarge}, KindModelTooLarge},
		"a reason that is kind": {map[string]string{keyCode: codeNoFit, keyReason: KindPromptTooLarge}, KindPromptTooLarge},
		"a code that is kind":   {map[string]string{keyCode: KindModelTooLarge, keyReason: "x"}, KindModelTooLarge},
		"no kind":               {map[string]string{keyCode: "no-server-has-model", keyReason: "no server has the model"}, ""},
	} {
		c := service(t, func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 409, tc.body) })
		_, err := c.Place(context.Background(), request, nil)
		var nf *ErrNoFit
		if !errors.As(err, &nf) {
			t.Fatalf("%s: %v", name, err)
		}
		if nf.Kind != tc.want {
			t.Errorf("%s: kind %q, want %q", name, nf.Kind, tc.want)
		}
	}
}

// A call that finds no room is held: it waits on the capacity counter, is placed when room comes, and the
// owner hears of the wait exactly once.
func TestAHeldCallIsFollowedToItsAnswerAndTheOwnerHearsOnce(t *testing.T) {
	svc := newRoomService(3)
	c := service(t, svc.handle)
	var heard []string
	rep, err := c.Place(context.Background(), request, func(reason string) { heard = append(heard, reason) })
	if err != nil || rep.Ticket != "tk" {
		t.Fatalf("%+v %v", rep, err)
	}
	if len(heard) != 1 || heard[0] != KindAcceleratorBusy {
		t.Errorf("the owner must hear of the wait once with its reason: %v", heard)
	}
	if got := svc.awaits.Load(); got != 2 {
		t.Errorf("each busy answer after the first waits for a change: %d awaits", got)
	}
}

// A wait that ends in a refusal no wait cures is a no-fit with its kind.
func TestAHeldCallThatEndsInNoFitIsANoFit(t *testing.T) {
	var places atomic.Int32
	c := service(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case routePlace:
			if places.Add(1) < 2 {
				writeJSON(w, http.StatusConflict, refusal(codeNoFit, reasonBusy))
				return
			}
			writeJSON(w, http.StatusConflict, refusal(KindPromptTooLarge, "no server's context holds it"))
		case routeCapacity:
			writeJSON(w, http.StatusOK, map[string]int{"version": 1})
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	})
	_, err := c.Place(context.Background(), request, nil)
	var nf *ErrNoFit
	if !errors.As(err, &nf) || nf.Kind != KindPromptTooLarge {
		t.Fatalf("%v", err)
	}
}

func TestAnUnreachableOrFailingServiceIsUnavailable(t *testing.T) {
	down := NewClient("http://127.0.0.1:1")
	failing := service(t, func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 503, refusal("not_leader", "standby")) })
	garbled := looseService(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("{")) })
	for name, c := range map[string]*Client{"down": down, "5xx": failing, "garbled 200": garbled} {
		_, err := c.Place(context.Background(), request, nil)
		var un *ErrUnavailable
		if !errors.As(err, &un) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestABadRequestIsNotAnExcuseToDegrade(t *testing.T) {
	c := service(t, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, 400, refusal("bad_request", "models is empty"))
	})
	_, err := c.Place(context.Background(), request, nil)
	var un *ErrUnavailable
	var nf *ErrNoFit
	if err == nil || errors.As(err, &un) || errors.As(err, &nf) {
		t.Fatalf("a 400 is a plain error: %v", err)
	}
}

func bound() Bound {
	return Bound{Default: "default", Aliases: map[string]Endpoint{
		aliasDefault: {Server: "gpu0", Endpoint: "http://bound", Model: modelBig},
		aliasTriage:  {Server: gpuOne, Endpoint: "http://small", Model: modelSmall},
	}}
}

func TestBoundPlacesOnTheOperatorsServerPerAlias(t *testing.T) {
	b := bound()
	for alias, want := range map[string]string{aliasDefault: modelBig, aliasTriage: modelSmall, "unknown": modelBig} {
		rep, err := b.Place(context.Background(), Request{Alias: alias}, nil)
		if err != nil || rep.Model != want || rep.Ticket != "" || rep.Reason != "bound" {
			t.Errorf("%s: %+v %v", alias, rep, err)
		}
	}
	if _, err := (Bound{}).Place(context.Background(), Request{}, nil); err == nil {
		t.Error("a bound placer with no endpoints must refuse")
	}
	if err := b.Release(context.Background(), Release{Ticket: "x"}); err != nil {
		t.Error(err)
	}
	if err := b.Plan(context.Background(), PlanRequest{}); err != nil {
		t.Error(err)
	}
}

func TestFallbackRunsDegradedOnlyWhenTheServiceIsUnavailable(t *testing.T) {
	f := Fallback{Primary: NewClient("http://127.0.0.1:1"), Bound: bound()}
	rep, err := f.Place(context.Background(), Request{Alias: aliasTriage}, nil)
	if err != nil || !rep.Degraded || rep.Model != modelSmall || rep.Ticket != "" {
		t.Fatalf("%+v %v", rep, err)
	}
	if err := f.Release(context.Background(), Release{}); err != nil {
		t.Errorf("a degraded call has nothing to release: %v", err)
	}

	noFit := service(t, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, 409, refusal(KindModelTooLarge, "no accelerator can hold it"))
	})
	f = Fallback{Primary: noFit, Bound: bound()}
	_, err = f.Place(context.Background(), request, nil)
	var nf *ErrNoFit
	if !errors.As(err, &nf) {
		t.Fatalf("a no-fit is the service's decision and must not be overridden: %v", err)
	}

	f = Fallback{Primary: NewClient("http://127.0.0.1:1"), Bound: Bound{}}
	if _, err := f.Place(context.Background(), request, nil); err == nil {
		t.Error("with nothing bound there is no floor to fall back to")
	}
}

func TestReleaseReportsTheCall(t *testing.T) {
	var released Release
	c := service(t, func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&released)
		w.WriteHeader(http.StatusNoContent)
	})
	if err := c.Release(context.Background(), Release{Ticket: "tk", OK: true, CompletionTokens: 9, DurationMs: 40}); err != nil {
		t.Fatal(err)
	}
	if released.Ticket != "tk" || released.CompletionTokens != 9 || !released.OK {
		t.Errorf("%+v", released)
	}
	if err := c.Release(context.Background(), Release{}); err != nil {
		t.Errorf("an empty ticket is nothing to release: %v", err)
	}
	bad := looseService(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(404) })
	if err := bad.Release(context.Background(), Release{Ticket: "x"}); err == nil {
		t.Error("a failed release is reported")
	}
}

func TestPlanSendsThePlan(t *testing.T) {
	var planned planBody
	var path string
	c := service(t, func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		_ = json.NewDecoder(r.Body).Decode(&planned)
		w.WriteHeader(http.StatusAccepted)
	})
	if err := c.Plan(context.Background(), PlanRequest{Crew: "c", Agent: "a", ThreadID: "t 1", Models: []string{"m"}, MayUnload: true}); err != nil {
		t.Fatal(err)
	}
	if want := fmt.Sprintf(routePlan, url.PathEscape("t 1")); path != want && path != fmt.Sprintf(routePlan, "t 1") {
		t.Errorf("the thread is in the path: %q", path)
	}
	if planned.Crew != "c" || len(planned.Models) != 1 || planned.Models[0].Name != "m" || !planned.MayUnload {
		t.Errorf("%+v", planned)
	}
	bad := looseService(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(404) })
	if err := bad.Plan(context.Background(), PlanRequest{}); err == nil {
		t.Error("a service without the route answers an error the caller may ignore")
	}
}

func TestParseNoFitReadsTheDeprecatedGPUBusyAsAcceleratorBusy(t *testing.T) {
	for name, body := range map[string]string{
		"kind":   `{"kind":"gpu-busy","reason":"x"}`,
		"reason": `{"reason":"gpu-busy"}`,
		"new":    `{"kind":"accelerator-busy"}`,
	} {
		if got := parseNoFit([]byte(body)); got.Kind != KindAcceleratorBusy {
			t.Errorf("%s: kind %q, want %q", name, got.Kind, KindAcceleratorBusy)
		}
	}
	if got := parseNoFit([]byte(`{"kind":"model-too-large"}`)); got.Kind != KindModelTooLarge {
		t.Errorf("other kinds are kept, got %q", got.Kind)
	}
}

func TestABudgetRefusalIsItsOwnError_neverANoFit(t *testing.T) {
	c := service(t, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, 409, map[string]any{keyCode: "budget_exhausted", keyReason: "used", "dimension": "acceleratorSeconds",
			"used": 60, "limit": 60, "resetsAt": "2026-12-14T18:00:00Z"})
	})
	_, err := c.Place(context.Background(), request, nil)
	var budget *ErrBudgetExhausted
	if !errors.As(err, &budget) {
		t.Fatalf("a budget refusal must be ErrBudgetExhausted: %v", err)
	}
	var nf *ErrNoFit
	if errors.As(err, &nf) {
		t.Fatal("a budget refusal is not a no-fit")
	}
	if budget.Dimension != DimensionAccelerator || budget.Used != 60 || budget.Limit != 60 || budget.ResetsAt != "2026-12-14T18:00:00Z" {
		t.Errorf("%+v", budget)
	}
	if want := "This Moot has used its call-seconds budget for this window (60 of 60). The window resets at 2026-12-14T18:00:00Z. No model call was made for this question."; budget.Error() != want {
		t.Errorf("the answer %q", budget.Error())
	}
}

func TestAnotherConflictIsStillANoFit(t *testing.T) {
	c := service(t, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, 409, refusal("no-server-has-model", "none has it"))
	})
	_, err := c.Place(context.Background(), request, nil)
	var nf *ErrNoFit
	if !errors.As(err, &nf) {
		t.Fatalf("%v", err)
	}
}

func TestAFallbackNeverTurnsABudgetRefusalIntoABoundCall(t *testing.T) {
	primary := service(t, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, 409, map[string]any{keyCode: "budget_exhausted", "dimension": "tokens", "used": 5, "limit": 5, "resetsAt": "t"})
	})
	f := Fallback{Primary: primary, Bound: Bound{Aliases: map[string]Endpoint{aliasDefault: {Server: "s", Endpoint: "http://e", Model: "m"}}, Default: aliasDefault}}
	rep, err := f.Place(context.Background(), request, nil)
	var budget *ErrBudgetExhausted
	if !errors.As(err, &budget) || rep.Degraded {
		t.Fatalf("the Moot's limit is the answer: %+v %v", rep, err)
	}
}

func TestAReportSendsTheOutcomeWithoutAServer(t *testing.T) {
	var got map[string]any
	c := service(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != routeOutcomes || r.Method != http.MethodPost {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		_ = json.NewDecoder(r.Body).Decode(&got)
		w.WriteHeader(http.StatusNoContent)
	})
	if err := c.Report(context.Background(), Outcome{Namespace: "ns", OK: true, PromptTokens: 5, DurationMs: 40}); err != nil {
		t.Fatal(err)
	}
	if got["namespace"] != "ns" || got["promptTokens"] != float64(5) || got["durationMs"] != float64(40) {
		t.Errorf("%v", got)
	}
	if _, has := got["server"]; has {
		t.Error("a report of a call that skipped placement names no server")
	}
}

func TestAReportTheServiceRefusesIsAnError(t *testing.T) {
	c := looseService(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) })
	if err := c.Report(context.Background(), Outcome{Namespace: "ns"}); err == nil {
		t.Fatal("a failed report is an error the caller counts")
	}
}

func TestReleaseCarriesTheNamespace(t *testing.T) {
	var got Release
	c := service(t, func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&got)
		w.WriteHeader(http.StatusNoContent)
	})
	if err := c.Release(context.Background(), Release{Ticket: "tk", Namespace: "ns", PromptTokens: 3}); err != nil {
		t.Fatal(err)
	}
	if got.Namespace != "ns" || got.PromptTokens != 3 {
		t.Errorf("%+v", got)
	}
}

func TestBoundAndAFallbackWithoutAReporterReportNothing(t *testing.T) {
	if err := (Bound{}).Report(context.Background(), Outcome{}); err != nil {
		t.Fatal(err)
	}
	if err := (Fallback{Primary: Bound{}}).Report(context.Background(), Outcome{}); err != nil {
		t.Fatal(err)
	}
}
