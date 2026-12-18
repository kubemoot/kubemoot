package placement

import (
	"context"
	"errors"
	"io"
	"net/http"
	"sync/atomic"
	"testing"
	"time"
)

const (
	reasonBusy = "every accelerator that can hold m is busy"
)

// roomService answers place with a busy 409 until room opens (after busyAnswers), then places; the capacity
// counter and the change await answer as the service does. waits collects the demand reports.
type roomService struct {
	busyAnswers int32
	places      atomic.Int32
	awaits      atomic.Int32
	waits       chan bool
}

func newRoomService(busyAnswers int32) *roomService {
	return &roomService{busyAnswers: busyAnswers, waits: make(chan bool, 8)}
}

func (s *roomService) handle(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case routePlace:
		if s.places.Add(1) <= s.busyAnswers {
			writeJSON(w, http.StatusConflict, refusal(codeNoFit, reasonBusy))
			return
		}
		writeJSON(w, http.StatusOK, placed(gpuOne, "m", "tk"))
	case routeCapacity:
		writeJSON(w, http.StatusOK, map[string]int{"version": 1})
	case routeAwait:
		writeJSON(w, http.StatusOK, map[string]any{"version": 2 + s.awaits.Add(1), "changed": true})
	case routeWaits:
		var body waitBody
		decodeBody(r, &body)
		s.waits <- body.Active
		w.WriteHeader(http.StatusNoContent)
	}
}

func TestACallWithNoRoomWaitsOnCapacityAndTheOwnerHearsOnce(t *testing.T) {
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

func TestTheServiceIsToldACallWaitsAndThatItStoppedWaiting(t *testing.T) {
	svc := newRoomService(2)
	c := service(t, svc.handle)
	if _, err := c.Place(context.Background(), request, nil); err != nil {
		t.Fatal(err)
	}
	if first, second := <-svc.waits, <-svc.waits; !first || second {
		t.Errorf("the wait is reported active, then ended: %v %v", first, second)
	}
}

func TestAWaitEndsInTheServicesOtherRefusal(t *testing.T) {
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

func TestACapacityCounterTheServiceCannotAnswerDegradesInsteadOfFailing(t *testing.T) {
	c := service(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == routePlace {
			writeJSON(w, http.StatusConflict, refusal(codeNoFit, reasonBusy))
			return
		}
		writeJSON(w, http.StatusServiceUnavailable, refusal("not_leader", "standby"))
	})
	f := Fallback{Primary: c, Bound: bound()}
	rep, err := f.Place(context.Background(), request, nil)
	if err != nil || !rep.Degraded {
		t.Fatalf("a wait the service cannot hold must run on the bound server: %+v %v", rep, err)
	}
}

func TestAServiceThatChangesAtOnceIsNotAskedInATightLoop(t *testing.T) {
	svc := newRoomService(4)
	c := service(t, svc.handle)
	started := time.Now()
	if _, err := c.Place(context.Background(), request, nil); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(started); svc.places.Load() != 5 || took < 3*waitPause {
		t.Fatalf("%d asks took %v; each ask after a busy answer waits at least %v", svc.places.Load(), took, waitPause)
	}
}

func TestTheCallersDisconnectEndsTheWait(t *testing.T) {
	held := make(chan struct{})
	c := service(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case routePlace:
			writeJSON(w, http.StatusConflict, refusal(codeNoFit, reasonBusy))
		case routeCapacity:
			writeJSON(w, http.StatusOK, map[string]int{"version": 1})
		case routeAwait:
			close(held)
			<-r.Context().Done() // the service holds the request until the caller leaves
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := c.Place(ctx, request, nil)
		done <- err
	}()
	<-held
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("want context.Canceled, got %v", err)
		}
	case <-time.After(5 * time.Second): // safety net: the wait ends on the caller's state, not on this clock
		t.Fatal("the wait did not end when the caller left")
	}
}

func TestAServiceThatNeverAnswersEndsOnTheCallersDeadline(t *testing.T) {
	c := looseService(t, func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body) // the server notices a gone caller once the body is read
		<-r.Context().Done()
	})
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	if _, err := c.Place(ctx, request, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("want the caller's deadline, got %v", err)
	}
}

func TestAnUnknownFootprintIsRefusedAtOnceAndNeverWaitedOn(t *testing.T) {
	var calls atomic.Int32
	c := service(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		writeJSON(w, http.StatusConflict, refusal(KindUnknownFootprint, "no server reports a size for m"))
	})
	var queued bool
	_, err := c.Place(context.Background(), request, func(string) { queued = true })
	var nf *ErrNoFit
	if !errors.As(err, &nf) || nf.Kind != KindUnknownFootprint || nf.busy {
		t.Fatalf("%v", err)
	}
	if queued || calls.Load() != 1 {
		t.Errorf("a refusal no wait cures is not waited on: queued=%v, %d calls", queued, calls.Load())
	}
}

func TestThePromptSizeInCharactersReachesTheService(t *testing.T) {
	var got placeBody
	c := service(t, func(w http.ResponseWriter, r *http.Request) {
		decodeBody(r, &got)
		writeJSON(w, http.StatusOK, placed(gpuOne, "m", "tk"))
	})
	asked := request
	asked.PromptChars, asked.MaxOutputTokens = 2000, 256
	if _, err := c.Place(context.Background(), asked, nil); err != nil {
		t.Fatal(err)
	}
	if got.PromptChars != 2000 || got.MaxOutputTokens != 256 {
		t.Errorf("%+v", got)
	}
}
