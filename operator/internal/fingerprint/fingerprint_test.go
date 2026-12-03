/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

// Package vectorstore is the operator's side of the installation's vector store, one
// PostgreSQL with the pgvector extension. It names a namespace's schema and role and a
// RAGSource's collection, reads the endpoint the installation setting gives, and
// provisions the schema and role as the administrator.
package fingerprint

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
)

// unit is the unit vector at angle theta in the plane of the first two axes of a 3-vector.
func unit(theta float64) []float32 {
	return []float32{float32(math.Cos(theta)), float32(math.Sin(theta)), 0}
}

func vectorsAt(theta float64) Vectors { return Vectors{unit(theta), unit(theta + 1), unit(theta + 2)} }

func TestTheSameWeightsOnAnotherAcceleratorStayWithinTheTolerance(t *testing.T) {
	// A rotation by 0.005 rad is a cosine of 0.9999875: noise of the size another kernel or batch size makes.
	if !Same(vectorsAt(0), vectorsAt(0.005)) {
		t.Errorf("similarity %v is below the tolerance %v", mustSimilarity(t, vectorsAt(0), vectorsAt(0.005)), Tolerance)
	}
	if !Same(vectorsAt(0), vectorsAt(0)) {
		t.Error("a measurement differs from itself")
	}
}

func TestAnotherRevisionOrQuantizationFallsBelowTheTolerance(t *testing.T) {
	// 0.02 rad is a cosine of 0.9998: small, but more than the same weights differ by.
	if Same(vectorsAt(0), vectorsAt(0.02)) {
		t.Errorf("similarity %v passes the tolerance %v", mustSimilarity(t, vectorsAt(0), vectorsAt(0.02)), Tolerance)
	}
	if Same(vectorsAt(0), vectorsAt(1.2)) {
		t.Error("a different model passes")
	}
}

func TestOneProbeThatMovedIsEnoughToDiffer(t *testing.T) {
	moved := vectorsAt(0)
	moved[2] = unit(2 + 0.3)
	if Same(vectorsAt(0), moved) {
		t.Error("two measurements pass though one probe moved well beyond the tolerance")
	}
}

func TestTheToleranceBoundaryIsInclusive(t *testing.T) {
	theta := math.Acos(Tolerance)
	a := Vectors{{1, 0, 0}}
	just := Vectors{{float32(math.Cos(theta * 0.99)), float32(math.Sin(theta * 0.99)), 0}}
	over := Vectors{{float32(math.Cos(theta * 1.05)), float32(math.Sin(theta * 1.05)), 0}}
	if !Same(a, just) || Same(a, over) {
		t.Errorf("just inside: %v, just outside: %v", Same(a, just), Same(a, over))
	}
}

func TestMeasurementsOfAnotherShapeAreNotTheSameModel(t *testing.T) {
	cases := map[string][2]Vectors{
		"no probes":           {nil, vectorsAt(0)},
		"fewer probes":        {vectorsAt(0), vectorsAt(0)[:2]},
		"another vector size": {{{1, 0}}, {{1, 0, 0}}},
		"an empty vector":     {{{}}, {{}}},
	}
	for name, c := range cases {
		if Same(c[0], c[1]) {
			t.Errorf("%s: the measurements are called the same", name)
		}
		if _, err := Similarity(c[0], c[1]); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestAZeroVectorMatchesNothing(t *testing.T) {
	if Same(Vectors{{0, 0, 0}}, Vectors{{0, 0, 0}}) {
		t.Error("two zero vectors are the same model")
	}
}

func TestTheProbeTextsAreFixedAndCopied(t *testing.T) {
	got := Texts()
	if len(got) != 3 || ProbeSet != "v1" {
		t.Fatalf("probe set %s has %d texts", ProbeSet, len(got))
	}
	got[0] = "changed"
	if Texts()[0] == "changed" {
		t.Error("a caller changed the probe texts")
	}
}

func embeddingServer(t *testing.T, fail bool) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		var req struct {
			Input string `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		theta := float64(len(req.Input))
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{{"embedding": unit(theta)}}})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestMeasureEmbedsEveryProbeAndTheSameServerGivesTheSameMeasurement(t *testing.T) {
	srv := embeddingServer(t, false)
	a, err := Measure(context.Background(), srv.Client(), srv.URL, "m")
	if err != nil || len(a) != len(Texts()) {
		t.Fatalf("got %d vectors, %v", len(a), err)
	}
	b, _ := Measure(context.Background(), srv.Client(), srv.URL, "m")
	if !Same(a, b) {
		t.Error("one server gave two different measurements")
	}
}

func TestMeasureReportsAServerThatCannotAnswer(t *testing.T) {
	srv := embeddingServer(t, true)
	if v, err := Measure(context.Background(), srv.Client(), srv.URL, "m"); err == nil {
		t.Errorf("got %v, want an error", v)
	}
}

func mustSimilarity(t *testing.T, a, b Vectors) float64 {
	t.Helper()
	s, err := Similarity(a, b)
	if err != nil {
		t.Fatal(err)
	}
	return s
}
