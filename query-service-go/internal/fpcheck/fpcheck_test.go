package fpcheck

import (
	"context"
	"errors"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/kubemoot/kubemoot/query-service-go/internal/registry"
)

// unit is the unit vector at angle theta in the plane of the first two axes.
func unit(theta float64) []float64 { return []float64{math.Cos(theta), math.Sin(theta), 0} }

type fakeEmbedder struct {
	mu    sync.Mutex
	tilt  float64
	err   error
	calls int
}

func (f *fakeEmbedder) Embed(_ context.Context, _, _, text string) ([]float64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	return unit(float64(len(text)) + f.tilt), nil
}

func (f *fakeEmbedder) set(tilt float64, err error) {
	f.mu.Lock()
	f.tilt, f.err = tilt, err
	f.mu.Unlock()
}

var probeTexts = []string{"one", "three", "seventeen"}

type fakeReader struct {
	probeSet string
	vectors  [][]float64
	found    bool
	err      error
}

func (r *fakeReader) Fingerprint(context.Context, *registry.Entry, string) (string, [][]float64, bool, error) {
	return r.probeSet, r.vectors, r.found, r.err
}

func recorded() *fakeReader {
	r := &fakeReader{probeSet: "v1", found: true}
	for _, t := range probeTexts {
		r.vectors = append(r.vectors, unit(float64(len(t))))
	}
	return r
}

func snapshot(t *testing.T, fingerprint string) *registry.Snapshot {
	t.Helper()
	doc := `{"sources":[{"name":"docs","vectorStore":{"endpoint":"db:5432/v","collection":"c","dimensions":3},` +
		`"embedding":{"endpoint":"http://e","model":"m"` + fingerprint + `}}]}`
	snap, err := registry.Build([]byte(doc), registry.Env{})
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

const withFingerprint = `,"fingerprint":{"id":"fp-1","probeSet":"v1","texts":["one","three","seventeen"]}`

type observer struct{ got []Result }

func (o *observer) Checked(_ string, r Result) { o.got = append(o.got, r) }

func verifyOnce(t *testing.T, e *fakeEmbedder, r *fakeReader, snap *registry.Snapshot) (*Verifier, *observer) {
	t.Helper()
	obs := &observer{}
	v := &Verifier{Embedder: e, Reader: r, Observer: obs, Retry: time.Millisecond}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	go func() { time.Sleep(50 * time.Millisecond); cancel() }()
	v.Verify(ctx, snap)
	return v, obs
}

func TestTheSameModelOnAnotherAcceleratorMatches(t *testing.T) {
	// 0.005 rad: a cosine of 0.9999875, the noise of another kernel or batch size.
	v, _ := verifyOnce(t, &fakeEmbedder{tilt: 0.005}, recorded(), snapshot(t, withFingerprint))
	if got := v.Status("docs"); got.State != Matched || v.NotReady("docs") != "" {
		t.Errorf("status = %+v, want matched and served", got)
	}
}

func TestAnotherModelMakesTheSourceNotReady(t *testing.T) {
	// 0.02 rad: a cosine of 0.9998, below the tolerance though close.
	v, obs := verifyOnce(t, &fakeEmbedder{tilt: 0.02}, recorded(), snapshot(t, withFingerprint))
	got := v.Status("docs")
	if got.State != Mismatched || v.NotReady("docs") == "" || got.Similarity >= Tolerance {
		t.Errorf("status = %+v, want mismatched and held back", got)
	}
	if len(obs.got) == 0 || obs.got[len(obs.got)-1].State != Mismatched {
		t.Error("the mismatch was not reported to the observer")
	}
}

func TestAVectorOfAnotherSizeIsAMismatch(t *testing.T) {
	r := recorded()
	for i := range r.vectors {
		r.vectors[i] = r.vectors[i][:2]
	}
	v, _ := verifyOnce(t, &fakeEmbedder{}, r, snapshot(t, withFingerprint))
	if v.Status("docs").State != Mismatched {
		t.Errorf("status = %+v", v.Status("docs"))
	}
}

func TestWhatCannotBeCheckedIsServedAndCheckedAgain(t *testing.T) {
	cases := map[string]struct {
		e *fakeEmbedder
		r *fakeReader
	}{
		"the database does not answer":     {&fakeEmbedder{}, &fakeReader{err: errors.New("refused")}},
		"the fingerprint is not there yet": {&fakeEmbedder{}, &fakeReader{}},
		"the model does not answer":        {&fakeEmbedder{err: errors.New("down")}, recorded()},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			v, _ := verifyOnce(t, c.e, c.r, snapshot(t, withFingerprint))
			if v.Status("docs").State != Unverified || v.NotReady("docs") != "" {
				t.Errorf("status = %+v, want unverified and still served", v.Status("docs"))
			}
		})
	}
}

func TestAnUnverifiedSourceIsCheckedAgainWhenTheModelAnswers(t *testing.T) {
	e := &fakeEmbedder{err: errors.New("down")}
	v := &Verifier{Embedder: e, Reader: recorded(), Retry: 5 * time.Millisecond}
	done := make(chan struct{})
	go func() { v.Verify(context.Background(), snapshot(t, withFingerprint)); close(done) }()
	time.Sleep(20 * time.Millisecond)
	e.set(0, nil)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the check never settled after the model came back")
	}
	if v.Status("docs").State != Matched {
		t.Errorf("status = %+v", v.Status("docs"))
	}
}

func TestASourceWithoutAFingerprintOrOfAnotherProbeSetIsNotChecked(t *testing.T) {
	e := &fakeEmbedder{tilt: 1}
	v, _ := verifyOnce(t, e, recorded(), snapshot(t, ""))
	if v.Status("docs").State != Unchecked || e.calls != 0 {
		t.Errorf("status = %+v after %d probes", v.Status("docs"), e.calls)
	}
	other := recorded()
	other.probeSet = "v0"
	if v, _ = verifyOnce(t, e, other, snapshot(t, withFingerprint)); v.NotReady("docs") != "" {
		t.Error("a fingerprint of another probe set held the source back")
	}
}

func TestAnUnchangedSourceIsNotProbedAgainWhenTheRegistryChanges(t *testing.T) {
	e := &fakeEmbedder{}
	v, _ := verifyOnce(t, e, recorded(), snapshot(t, withFingerprint))
	before := e.calls
	v.Verify(context.Background(), snapshot(t, withFingerprint))
	if e.calls != before {
		t.Errorf("%d probes after an unchanged registry", e.calls-before)
	}
	// A new fingerprint id is a change: the source is checked again.
	changed := `,"fingerprint":{"id":"fp-2","probeSet":"v1","texts":["one","three","seventeen"]}`
	v.Verify(context.Background(), snapshot(t, changed))
	if e.calls == before {
		t.Error("a source with a new fingerprint was not checked")
	}
}

func TestToleranceIsTheOperatorsValue(t *testing.T) {
	// The operator's fingerprint.Tolerance is 0.9999; the two copies must stay equal.
	if Tolerance != 0.9999 {
		t.Errorf("Tolerance = %v, want 0.9999 as in the operator", Tolerance)
	}
}

func TestAZeroVectorMatchesNothing(t *testing.T) {
	if got := cosine([]float64{0, 0}, []float64{0, 0}); got != 0 {
		t.Errorf("cosine of zero vectors = %v", got)
	}
}
