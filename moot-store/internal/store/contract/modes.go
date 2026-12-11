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
	h.wantStatus(moot, withMode(fact("m", textFirstWords, "c1", ""), store.WriteAdd), store.Accepted)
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

// racers runs each function at once and waits for all of them.
func racers(fns ...func()) {
	var wg sync.WaitGroup
	for _, fn := range fns {
		wg.Add(1)
		go func() { defer wg.Done(); fn() }()
	}
	wg.Wait()
}

// storedText is the text of the one fact of the id the Moot's scope holds, "" when there is none. It fails the
// test when the scope holds the id twice.
func (h *harness) storedText(id string) string {
	h.t.Helper()
	facts, err := h.s.Export(h.ctx, moot)
	h.must(err)
	text, n := "", 0
	for _, f := range facts {
		if f.ID == id {
			text, n = f.Text, n+1
		}
	}
	if n > 1 {
		h.t.Fatalf("%s is stored %d times", id, n)
	}
	return text
}

// writeModesAreAtomic races many adds of one id (one wins), then an add against an edit, two edits, and an
// edit against a delete, each over several rounds, and checks the stored state each time.
func writeModesAreAtomic(t *testing.T, f Factory) {
	h := newHarness(t, f, nil)
	const n = 16
	var wins, exists, other int
	var mu sync.Mutex
	fns := make([]func(), n)
	for i := range fns {
		fns[i] = func() {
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
		}
	}
	racers(fns...)
	if wins != 1 || exists != n-1 || other != 0 {
		t.Fatalf("of %d concurrent adds one wins: wins=%d exists=%d other=%d", n, wins, exists, other)
	}
	if got := h.storedText("race"); got == "" {
		t.Fatal("the winning add left no fact")
	}
	for round := 0; round < 8; round++ {
		id := "r-" + string(rune('a'+round))
		addVsEdit(h, id+"-ae")
		editVsEdit(h, id+"-ee")
		editVsDelete(h, id+"-ed")
	}
}

// addVsEdit: the add of a free id always wins; the edit lands after it, so the text is the edit's, or finds
// nothing, so the text is the add's. The edit never creates the fact.
func addVsEdit(h *harness, id string) {
	var addErr, editErr error
	racers(
		func() {
			_, addErr = h.s.Write(h.ctx, moot, withMode(fact(id, "added words", "c1", ""), store.WriteAdd))
		},
		func() {
			_, editErr = h.s.Write(h.ctx, moot, withMode(fact(id, textEditedWords, "c2", ""), store.WriteEdit))
		},
	)
	want := "added words"
	if editErr == nil {
		want = textEditedWords
	} else if !errors.Is(editErr, store.ErrNotFound) {
		h.t.Fatalf("an edit lands or finds nothing: %v", editErr)
	}
	if addErr != nil {
		h.t.Fatalf("the add of a free id always wins: %v", addErr)
	}
	if got := h.storedText(id); got != want {
		h.t.Fatalf("add against edit (edit err %v): stored %q, want %q", editErr, got, want)
	}
}

// editVsEdit: both edits of a live fact land, one after the other, and the stored text is one of the two.
func editVsEdit(h *harness, id string) {
	h.wantStatus(moot, withMode(fact(id, textFirstWords, "c1", ""), store.WriteAdd), store.Accepted)
	var errA, errB error
	racers(
		func() {
			_, errA = h.s.Write(h.ctx, moot, withMode(fact(id, "edit A words", "c2", ""), store.WriteEdit))
		},
		func() {
			_, errB = h.s.Write(h.ctx, moot, withMode(fact(id, "edit B words", "c3", ""), store.WriteEdit))
		},
	)
	if errA != nil || errB != nil {
		h.t.Fatalf("both edits of a live fact land: %v %v", errA, errB)
	}
	if got := h.storedText(id); got != "edit A words" && got != "edit B words" {
		h.t.Fatalf("edit against edit: stored %q, want one of the two edits", got)
	}
}

// editVsDelete: whichever runs first, the fact ends deleted and forgotten, the delete finds it, and the edit
// either landed before the delete or found nothing: it never brings the fact back.
func editVsDelete(h *harness, id string) {
	h.wantStatus(moot, withMode(fact(id, textFirstWords, "c1", ""), store.WriteAdd), store.Accepted)
	var editErr, delErr error
	var deleted bool
	racers(
		func() {
			_, editErr = h.s.Write(h.ctx, moot, withMode(fact(id, textEditedWords, "c2", ""), store.WriteEdit))
		},
		func() { deleted, delErr = h.s.DeleteFact(h.ctx, moot, id) },
	)
	if delErr != nil || !deleted {
		h.t.Fatalf("the delete finds the fact: %v %v", deleted, delErr)
	}
	if editErr != nil && !errors.Is(editErr, store.ErrNotFound) {
		h.t.Fatalf("an edit lands or finds nothing: %v", editErr)
	}
	if got := h.storedText(id); got != "" {
		h.t.Fatalf("edit against delete (edit err %v): the fact came back as %q", editErr, got)
	}
	h.wantForgotten(moot, []string{id}, id)
}
