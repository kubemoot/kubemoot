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

// retrieval_metrics.go is what the operator measures about retrieval: how index builds end and how long
// they take, why indexes are rebuilt, what the embedding fingerprint probes find, and whether a
// namespace's schema in the vector store could be provisioned. They are served on the operator's metrics
// endpoint with controller-runtime's own metrics, under stable names documented in
// docs/operating/observability.md and drawn by the kubemoot-retrieval Grafana dashboard.
package controller

import (
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"sigs.k8s.io/controller-runtime/pkg/metrics"
)

// The label names and values of the retrieval metrics.
const (
	labelNS         = "ragsource_namespace"
	labelRAGSourceM = "ragsource"
	labelOutcome    = "outcome"
	labelReason     = "reason"
	labelResult     = "result"
	labelWhere      = "where"
	labelEmbedModel = "embeddingmodel"

	outcomeSuccess   = "success"
	outcomeFailed    = "failed"
	outcomeDiscarded = "discarded"

	probeOK       = "ok"
	probeMismatch = "mismatch"
	probeError    = "error"

	probeAtBind        = "bind"
	probeBeforeBuild   = "before_build"
	probeAfterBuild    = "after_build"
	rebuildForModel    = "model"
	rebuildForIdentity = "identity"
	rebuildForPrint    = "fingerprint"
	rebuildForStore    = "store"
)

var (
	indexBuilds = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "kubemoot_rag_index_builds_total",
		Help: "Index builds of each RAGSource by how they ended: success, failed, or discarded (the embedding model changed while the build ran)",
	}, []string{labelNS, labelRAGSourceM, labelOutcome})
	indexBuildSeconds = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "kubemoot_rag_index_build_seconds",
		Help:    "How long index builds of each RAGSource ran, by how they ended",
		Buckets: []float64{15, 30, 60, 120, 300, 600, 1200, 1800, 3600, 7200},
	}, []string{labelNS, labelRAGSourceM, labelOutcome})
	rebuildsStarted = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "kubemoot_rag_rebuilds_started_total",
		Help: "Index rebuilds started beside a serving index, by why: model (another model, server or vector size), " +
			"identity (other weights), fingerprint (the model embeds differently) or store (the vector store moved)",
	}, []string{labelNS, labelRAGSourceM, labelReason})
	fingerprintProbes = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "kubemoot_embedding_fingerprint_probes_total",
		Help: "Embedding fingerprint probes by result (ok, mismatch, error) and where they ran: bind (an EmbeddingModel " +
			"measured), before_build or after_build (an index build checked the model)",
	}, []string{labelNS, labelEmbedModel, labelWhere, labelResult})
	vectorStoreProvisions = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "kubemoot_vectorstore_provisions_total",
		Help: "Provisionings of a namespace's schema and role in the vector store, by result (ok or error)",
	}, []string{labelResult})
)

func init() {
	metrics.Registry.MustRegister(indexBuilds, indexBuildSeconds, rebuildsStarted, fingerprintProbes, vectorStoreProvisions)
}

// recordIndexBuild counts a finished build and observes how long it ran (0 when the Job reported no times).
func recordIndexBuild(namespace, ragSource, outcome string, took time.Duration) {
	indexBuilds.WithLabelValues(namespace, ragSource, outcome).Inc()
	if took > 0 {
		indexBuildSeconds.WithLabelValues(namespace, ragSource, outcome).Observe(took.Seconds())
	}
}

// recordProbe counts one fingerprint probe.
func recordProbe(namespace, embeddingModel, where, result string) {
	fingerprintProbes.WithLabelValues(namespace, embeddingModel, where, result).Inc()
}
