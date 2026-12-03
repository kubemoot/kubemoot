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

package controller

import (
	"context"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/fingerprint"
)

const (
	metricNS          = "metrics-ns"
	metricOtherServer = "metric-other-server"
)

func TestAnIndexBuildIsCountedByOutcomeAndTimed(t *testing.T) {
	before := testutil.ToFloat64(indexBuilds.WithLabelValues(metricNS, "docs", outcomeSuccess))
	recordIndexBuild(metricNS, "docs", outcomeSuccess, 90*time.Second)
	recordIndexBuild(metricNS, "docs", outcomeFailed, 0)

	if got := testutil.ToFloat64(indexBuilds.WithLabelValues(metricNS, "docs", outcomeSuccess)); got != before+1 {
		t.Errorf("successes = %v, want %v", got, before+1)
	}
	if got := testutil.ToFloat64(indexBuilds.WithLabelValues(metricNS, "docs", outcomeFailed)); got < 1 {
		t.Errorf("failures = %v", got)
	}
	if n := testutil.CollectAndCount(indexBuildSeconds); n == 0 {
		t.Error("a build that ran for 90 seconds was not timed")
	}
}

func TestARebuildIsCountedWithItsReason(t *testing.T) {
	base := kubemootv1alpha1.IndexProvenance{Model: "m", Server: "s", Dimensions: 3,
		Identity: &kubemootv1alpha1.ModelIdentity{Digest: "a"}, Fingerprint: &kubemootv1alpha1.EmbeddingFingerprint{ID: "1", ProbeSet: "v1"}}
	changed := func(edit func(*kubemootv1alpha1.IndexProvenance)) kubemootv1alpha1.IndexProvenance {
		c := *base.DeepCopy()
		edit(&c)
		return c
	}
	cases := map[string]kubemootv1alpha1.IndexProvenance{
		rebuildForModel:    changed(func(p *kubemootv1alpha1.IndexProvenance) { p.Server = metricOtherServer }),
		rebuildForIdentity: changed(func(p *kubemootv1alpha1.IndexProvenance) { p.Identity = &kubemootv1alpha1.ModelIdentity{Digest: "b"} }),
		rebuildForPrint: changed(func(p *kubemootv1alpha1.IndexProvenance) {
			p.Fingerprint = &kubemootv1alpha1.EmbeddingFingerprint{ID: "2", ProbeSet: "v1"}
		}),
		rebuildForStore: base,
	}
	for want, to := range cases {
		if got := rebuildReason(base, to); got != want {
			t.Errorf("reason = %q, want %q", got, want)
		}
	}
}

func TestAStartedRebuildIsCounted(t *testing.T) {
	h := newIndexHarness(t, idxNewServer, idxNewURL, 768)
	before := testutil.ToFloat64(rebuildsStarted.WithLabelValues(idxNS, h.rag.Name, rebuildForModel))

	h.reconcile()

	if got := testutil.ToFloat64(rebuildsStarted.WithLabelValues(idxNS, h.rag.Name, rebuildForModel)); got != before+1 {
		t.Errorf("rebuilds for a new server = %v, want %v", got, before+1)
	}
}

func TestProbesAreCountedByWhereAndResult(t *testing.T) {
	h, srv, _ := fingerprintHarness(t)
	okBefore := testutil.ToFloat64(fingerprintProbes.WithLabelValues(idxNS, h.em.Name, probeBeforeBuild, probeOK))
	badBefore := testutil.ToFloat64(fingerprintProbes.WithLabelValues(idxNS, h.em.Name, probeBeforeBuild, probeMismatch))

	h.r.liveMatchesRecorded(context.Background(), h.em, probeBeforeBuild)
	srv.setTilt(0.5)
	h.r.liveMatchesRecorded(context.Background(), h.em, probeBeforeBuild)

	if got := testutil.ToFloat64(fingerprintProbes.WithLabelValues(idxNS, h.em.Name, probeBeforeBuild, probeOK)); got != okBefore+1 {
		t.Errorf("ok probes = %v", got)
	}
	if got := testutil.ToFloat64(fingerprintProbes.WithLabelValues(idxNS, h.em.Name, probeBeforeBuild, probeMismatch)); got != badBefore+1 {
		t.Errorf("mismatching probes = %v", got)
	}
	if fingerprint.Tolerance == 0 {
		t.Fatal("no tolerance")
	}
}

func TestProvisioningIsCountedByResult(t *testing.T) {
	ok := testutil.ToFloat64(vectorStoreProvisions.WithLabelValues(probeOK))
	v, _, _ := newStores(t, vsTestEndpnt, vsAdminSecret())
	if err := v.Ensure(context.Background(), vsTestNS); err != nil {
		t.Fatal(err)
	}
	if got := testutil.ToFloat64(vectorStoreProvisions.WithLabelValues(probeOK)); got != ok+1 {
		t.Errorf("provisionings = %v, want %v", got, ok+1)
	}
}
