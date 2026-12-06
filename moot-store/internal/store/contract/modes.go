package contract

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/kubemoot/kubemoot/moot-store/internal/store"
)

func withMode(f store.Fact, m store.WriteMode) store.Fact {
	f.Mode = m
	return f
}

func (h *harness) wantErr(ref store.ScopeRef, f store.Fact, want error) {
	h.t.Helper()
	if _, err := h.s.Write(h.ctx, ref, f); !errors.Is(err, want) {
		h.t.Fatalf("writing %s in mode %q: want %v, got %v", f.ID, f.Mode, want, err)
	}
}

// writeModes pins the conditions of an add and an edit, in the expected and the unexpected cases.
func writeModes(t *testing.T, f Factory) {
	h := newHarness(t, f, func(c *store.Config) { c.FactTTL = 10 * time.Hour })
	// An add creates; the second add of the id fails and leaves the first text.
	h.wantStatus(moot, withMode(fact("m", "first words", "c1", ""), store.WriteAdd), store.Accepted)
	h.wantErr(moot, withMode(fact("m", "second words", "c1", ""), store.WriteAdd), store.ErrExists)
	h.wantIDs(h.recall(moot, "first", 1), "m")
	// An edit of a missing id fails and creates nothing.
	h.wantErr(moot, withMode(fact("none", "never made", "c1", ""), store.WriteEdit), store.ErrNotFound)
	if got := h.recall(moot, "never made", 5); len(got) != 1 {
		t.Fatalf("a failed edit must create nothing: %+v", got)
	}
	// An edit of a live id replaces (other text) or merges (same text).
	h.wantStatus(moot, withMode(fact("m", "other words", "c2", ""), store.WriteEdit), store.Replaced)
	h.wantStatus(moot, withMode(fact("m", "other words", "c3", ""), store.WriteEdit), store.Merged)
	// A mode the contract does not define is refused.
	h.wantErr(moot, withMode(fact("m", "x words", "c1", ""), "upsert"), store.ErrInvalid)
	// An expired fact is not there: an edit fails, an add takes the id.
	h.wantStatus(moot, withMode(fact("old", "short lived", "c1", ""), store.WriteAdd), store.Accepted)
	h.clk.Advance(11 * time.Hour)
	h.wantErr(moot, withMode(fact("old", "edited late", "c1", ""), store.WriteEdit), store.ErrNotFound)
	h.wantStatus(moot, withMode(fact("old", "added again", "c1", ""), store.WriteAdd), store.Accepted)
}

// writeModesForgotten pins that an erased fact is gone for an edit, and an add of it is refused.
func writeModesForgotten(t *testing.T, f Factory) {
	h := newHarness(t, f, nil)
	h.write(crewRef("a"), fact("gone", "to be erased", "c1", ""))
	if ok, err := h.s.DeleteFact(h.ctx, crewRef("a"), "gone"); err != nil || !ok {
		t.Fatalf("delete: %v %v", ok, err)
	}
	h.wantErr(crewRef("a"), withMode(fact("gone", "back again", "c1", ""), store.WriteEdit), store.ErrNotFound)
	h.wantRefused(crewRef("a"), withMode(fact("gone", "back again", "c1", ""), store.WriteAdd))
}

// writeModesAreAtomic races many adds of one id: exactly one wins. It then races an add and an edit of one
// free id: the add always wins, and the edit lands after it or finds nothing, never creating the fact itself.
func writeModesAreAtomic(t *testing.T, f Factory) {
	h := newHarness(t, f, nil)
	const racers = 16
	var wins, exists, other int
	var mu sync.Mutex
	var wg sync.WaitGroup
	for i := 0; i < racers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := h.s.Write(h.ctx, moot, withMode(fact("race", "words "+string(rune('a'+i)), "c1", ""), store.WriteAdd))
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				wins++
			case errors.Is(err, store.ErrExists):
				exists++
			default:
				other++
			}
		}()
	}
	wg.Wait()
	if wins != 1 || exists != racers-1 || other != 0 {
		t.Fatalf("of %d concurrent adds one wins: wins=%d exists=%d other=%d", racers, wins, exists, other)
	}
	addEditRace(h)
}

// addEditRace races an add and an edit of ids no fact holds, over several rounds.
func addEditRace(h *harness) {
	for round := 0; round < 8; round++ {
		id := "ae-" + string(rune('a'+round))
		var addErr, editErr error
		var addRc, editRc store.Receipt
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			addRc, addErr = h.s.Write(h.ctx, moot, withMode(fact(id, "added words", "c1", ""), store.WriteAdd))
		}()
		go func() {
			defer wg.Done()
			editRc, editErr = h.s.Write(h.ctx, moot, withMode(fact(id, "edited words", "c2", ""), store.WriteEdit))
		}()
		wg.Wait()
		if addErr != nil || addRc.Status != store.Accepted {
			h.t.Fatalf("the add of a free id always wins: %+v %v", addRc, addErr)
		}
		if editErr != nil && !errors.Is(editErr, store.ErrNotFound) {
			h.t.Fatalf("an edit either lands after the add or finds nothing: %+v %v", editRc, editErr)
		}
	}
}
