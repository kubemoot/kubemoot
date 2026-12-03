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

// Package fingerprint measures how an embedding model embeds a fixed set of probe texts and
// compares two measurements. A change of weights, quantization or serving engine that would
// break retrieval shows up as probes that no longer embed alike, on any engine, including a
// hosted API that reports no checksum. The same weights give slightly different floats on another
// accelerator, batch size or kernel, so measurements are compared by cosine similarity with a
// tolerance, never by a hash.
package fingerprint

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"

	"github.com/kubemoot/kubemoot/operator/internal/embedding"
)

// ProbeSet is the version of the probe texts. A change to the texts is a new version, and
// measurements of different versions are never compared.
const ProbeSet = "v1"

// Tolerance is the least cosine similarity two measurements of one model may have, per probe.
// The same weights on another accelerator, batch size or kernel stay above it by a wide margin;
// a different revision, quantization or model falls below it.
const Tolerance = 0.9999

// texts are the probes: short, unrelated, in different registers, so a change in any part of the
// model moves at least one of them.
var texts = []string{
	"The quick brown fox jumps over the lazy dog.",
	"Reconcile the desired state of the cluster with what is observed, then record the result in the status.",
	"Bonjour, comment allez-vous aujourd'hui? 今日はいい天気ですね。",
}

// Texts are the probe texts of ProbeSet, in order. The slice is a copy.
func Texts() []string { return append([]string(nil), texts...) }

// Vectors are the unit-length embeddings of the probe texts, one per text.
type Vectors [][]float32

// Measure embeds the probe texts through the server at endpoint.
func Measure(ctx context.Context, client *http.Client, endpoint, model string) (Vectors, error) {
	out := make(Vectors, 0, len(texts))
	for _, t := range texts {
		v, err := embedding.Embed(ctx, client, endpoint, model, t)
		if err != nil {
			return nil, fmt.Errorf("probe the embedding model: %w", err)
		}
		out = append(out, v)
	}
	return out, nil
}

// ErrIncomparable means two measurements do not have the same shape (another number of probes
// or another vector size), which is itself a difference: the model embeds differently.
var ErrIncomparable = errors.New("the measurements have a different shape")

// Similarity is the lowest cosine similarity over the probes of two measurements.
func Similarity(a, b Vectors) (float64, error) {
	if len(a) == 0 || len(a) != len(b) {
		return 0, ErrIncomparable
	}
	lowest := 1.0
	for i := range a {
		if len(a[i]) == 0 || len(a[i]) != len(b[i]) {
			return 0, ErrIncomparable
		}
		if c := cosine(a[i], b[i]); c < lowest {
			lowest = c
		}
	}
	return lowest, nil
}

// Same reports whether two measurements are of the same model: every probe at least Tolerance alike.
func Same(a, b Vectors) bool {
	s, err := Similarity(a, b)
	return err == nil && s >= Tolerance
}

func cosine(a, b []float32) float64 {
	var dot, na, nb float64
	for i := range a {
		dot += float64(a[i]) * float64(b[i])
		na += float64(a[i]) * float64(a[i])
		nb += float64(b[i]) * float64(b[i])
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb))
}
