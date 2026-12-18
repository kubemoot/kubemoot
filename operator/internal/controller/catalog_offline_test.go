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
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	aiv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const (
	offlineRig0 = "vllm-rig0"
	offlineRig1 = "vllm-rig1"
	offlineRig2 = "vllm-rig2"
	offlineRig3 = "vllm-rig3"
	readyCPU    = "vllm-cpu"
)

// opKey is a server's namespace/name key in the operator's namespace.
func opKey(name string) string { return selOpNS + "/" + name }

// offlineServer is a server that advertises a model but is not Ready.
func offlineServer(name, model string) *aiv1alpha1.ModelServer {
	p := opServer(name, aiv1alpha1.ServerTypeVLLM, catEntryOf(model, aiv1alpha1.SizeMedium))
	p.Status.Ready = false
	return p
}

// entry is one catalog candidate: a model a server in the operator's namespace advertises.
func entry(server, model string) aiv1alpha1.Model {
	return aiv1alpha1.Model{
		ObjectMeta: metav1.ObjectMeta{Name: server + "/" + model, Namespace: selOpNS},
		Spec:       aiv1alpha1.ModelSpec{ServerRef: server, Model: model},
	}
}

// notReadyOf marks servers as not Ready, one advertised candidate each.
func notReadyOf(servers ...string) map[string]int {
	out := map[string]int{}
	for _, s := range servers {
		out[opKey(s)]++
	}
	return out
}

func TestNoMatchReasonSeparatesModelsOnOfflineServers(t *testing.T) {
	rule := &aiv1alpha1.SchedulingRule{Phase: phaseMulling}
	cluster := func(models []aiv1alpha1.Model, notReady map[string]int) modelSource {
		return modelSource{Mode: catalogModeCluster, Models: models, NotReady: notReady}
	}
	tests := map[string]struct {
		src  modelSource
		want string
	}{
		"none offline keeps the plain count": {
			src:  cluster([]aiv1alpha1.Model{entry(readyCPU, "a"), entry(readyCPU, "b")}, nil),
			want: "no model in the cluster catalog (2 available) meets the requirements of phase=mulling",
		},
		"all offline names every server": {
			src: cluster([]aiv1alpha1.Model{entry(offlineRig0, "a"), entry(offlineRig0, "b"), entry(offlineRig1, "c"), entry(offlineRig2, "d")},
				notReadyOf(offlineRig0, offlineRig1, offlineRig2)),
			want: "0 of 4 catalog models are served now; the rest are only on model servers that are not Ready (vllm-rig0, vllm-rig1, vllm-rig2)",
		},
		"some offline counts the rest as served": {
			src: cluster([]aiv1alpha1.Model{entry(readyCPU, "a"), entry(readyCPU, "b"), entry(readyCPU, "c"), entry(offlineRig1, "d"), entry(offlineRig1, "e")},
				notReadyOf(offlineRig1)),
			want: "3 of 5 catalog models are served now; the rest are only on model servers that are not Ready (vllm-rig1)",
		},
		"a model on two offline servers counts once": {
			src: cluster([]aiv1alpha1.Model{entry(offlineRig0, "a"), entry(offlineRig1, "a"), entry(offlineRig2, "b")},
				notReadyOf(offlineRig0, offlineRig1, offlineRig2)),
			want: "0 of 2 catalog models are served now; the rest are only on model servers",
		},
		"a model on an offline and a Ready server is served": {
			src: cluster([]aiv1alpha1.Model{entry(offlineRig0, "a"), entry(readyCPU, "a"), entry(offlineRig0, "b")},
				notReadyOf(offlineRig0)),
			want: "1 of 2 catalog models are served now; the rest are only on model servers that are not Ready (vllm-rig0)",
		},
		"more than three servers are capped": {
			src: cluster([]aiv1alpha1.Model{entry(offlineRig0, "a"), entry(offlineRig1, "b"), entry(offlineRig2, "c"), entry(offlineRig3, "d")},
				notReadyOf(offlineRig3, offlineRig2, offlineRig1, offlineRig0)),
			want: "not Ready (vllm-rig0, vllm-rig1, vllm-rig2 and 1 more)",
		},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			got := noMatchReason(phaseMulling, rule, tc.src, selNS)
			if !strings.HasPrefix(got, "no model") || !strings.Contains(got, tc.want) {
				t.Errorf("reason %q lacks %q", got, tc.want)
			}
		})
	}
}

func TestModelSourceCountsOnlyServersThatAreNotReadyAsOffline(t *testing.T) {
	r, _ := catalogReconciler(t,
		opServer(readyCPU, aiv1alpha1.ServerTypeVLLM, catEntryOf(selModel8, aiv1alpha1.SizeSmall)),
		offlineServer(offlineRig0, candModel14), offlineServer(offlineRig1, candModel32))
	src, err := r.modelSource(context.Background(), selNS)
	if err != nil {
		t.Fatal(err)
	}
	if len(src.Models) != 3 || src.NotReady[opKey(offlineRig0)] != 1 || src.NotReady[opKey(offlineRig1)] != 1 || len(src.NotReady) != 2 {
		t.Errorf("source = %d models, offline %v", len(src.Models), src.NotReady)
	}
}

func pickWith(t *testing.T, servers ...*aiv1alpha1.ModelServer) (*modelPick, error) {
	t.Helper()
	objs := make([]client.Object, 0, len(servers)+1)
	objs = append(objs, pilotPolicy())
	for _, s := range servers {
		objs = append(objs, s)
	}
	r, _ := catalogReconciler(t, objs...)
	return r.pickModel(context.Background(), pilotAgent(candAgent), phaseMulling)
}

// Selection never picks a model whose server is offline, and the failure says why.
func TestPickModelFailsNamingTheOfflineServersWhenOnlyTheyServe(t *testing.T) {
	pick, err := pickWith(t, offlineServer(offlineRig0, candModel14), offlineServer(offlineRig1, candModel32))
	if err == nil || !strings.HasPrefix(err.Error(), "no model") || !strings.Contains(err.Error(), "that are not Ready (vllm-rig0, vllm-rig1)") {
		t.Fatalf("pick = %+v err %v, want a no-model error naming the offline servers", pick, err)
	}
}

func TestPickModelSkipsAnOfflineServerForAReadyOne(t *testing.T) {
	pick, err := pickWith(t, offlineServer(offlineRig0, candModel32), opServer(readyCPU, aiv1alpha1.ServerTypeVLLM, catEntryOf(selModel8, aiv1alpha1.SizeSmall)))
	if err != nil || !strings.Contains(pick.ModelID, selModel8) {
		t.Fatalf("pick = %+v err %v, want %s", pick, err, selModel8)
	}
}

// A server is serving only when Ready: Failed, Pending and a missing status all leave Ready false.
func TestModelSourceTreatsEveryNotReadyServerAsNotServing(t *testing.T) {
	failed := offlineServer(offlineRig0, candModel14)
	failed.Status.Phase = "Failed"
	pending := offlineServer(offlineRig1, candModel32)
	pending.Status.Phase = "Pending"
	noStatus := &aiv1alpha1.ModelServer{ObjectMeta: offlineServer(offlineRig2, "x").ObjectMeta}
	empty := opServer(offlineRig3, aiv1alpha1.ServerTypeVLLM)
	empty.Status.Ready = false
	r, _ := catalogReconciler(t, failed, pending, noStatus, empty)
	src, err := r.modelSource(context.Background(), selNS)
	if err != nil {
		t.Fatal(err)
	}
	if len(src.Models) != 2 || len(src.NotReady) != 2 || src.NotReady[opKey(offlineRig2)] != 0 || src.NotReady[opKey(offlineRig3)] != 0 {
		t.Errorf("source = %d models, not ready %v", len(src.Models), src.NotReady)
	}
}

// A model on a not-Ready and a Ready server is one catalog model, and it is served; an absent (present:false) entry is no candidate
// at all, on either kind of server, because serverCandidates skips it.
func TestModelSourceCountsASharedModelOnTheReadyServerAndSkipsAbsentEntries(t *testing.T) {
	ready := opServer(readyCPU, aiv1alpha1.ServerTypeVLLM, catEntryOf(selModel8, aiv1alpha1.SizeSmall))
	down := offlineServer(offlineRig0, selModel8)
	gone := opServer(offlineRig1, aiv1alpha1.ServerTypeVLLM, catEntryOf("gone", ""))
	gone.Status.Models[0].Present = false
	gone.Status.Ready = false
	r, _ := catalogReconciler(t, ready, down, gone)
	src, err := r.modelSource(context.Background(), selNS)
	if err != nil {
		t.Fatal(err)
	}
	if len(src.Models) != 2 || src.NotReady[opKey(offlineRig0)] != 1 || len(src.NotReady) != 1 {
		t.Errorf("source = %d models, not ready %v", len(src.Models), src.NotReady)
	}
	if got := noMatchReason(phaseMulling, nil, src, selNS); !strings.Contains(got, "no model in the cluster catalog (1 available)") {
		t.Errorf("reason = %q", got)
	}
}
