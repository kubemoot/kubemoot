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

// offlineServer is a server that advertises a model but is not Ready.
func offlineServer(name, model string) *aiv1alpha1.ModelServer {
	p := opServer(name, aiv1alpha1.ServerTypeVLLM, catEntryOf(model, aiv1alpha1.SizeMedium))
	p.Status.Ready = false
	return p
}

func TestNoMatchReasonSeparatesModelsOnOfflineServers(t *testing.T) {
	rule := &aiv1alpha1.SchedulingRule{Phase: phaseMulling}
	models := func(n int) []aiv1alpha1.Model { return make([]aiv1alpha1.Model, n) }
	tests := map[string]struct {
		src  modelSource
		want string
	}{
		"none offline keeps the plain count": {
			src:  modelSource{Mode: catalogModeCluster, Models: models(4)},
			want: "no model in the cluster catalog (4 available) meets the requirements of phase=mulling",
		},
		"all offline names every server": {
			src:  modelSource{Mode: catalogModeCluster, Models: models(4), Offline: map[string]int{offlineRig0: 2, offlineRig1: 1, offlineRig2: 1}},
			want: "0 of 4 catalog models are served now; 4 are on model servers that are offline (vllm-rig0, vllm-rig1, vllm-rig2)",
		},
		"some offline counts the rest as served": {
			src:  modelSource{Mode: catalogModeCluster, Models: models(5), Offline: map[string]int{offlineRig1: 2}},
			want: "3 of 5 catalog models are served now; 2 are on model servers that are offline (vllm-rig1)",
		},
		"more than three servers are capped": {
			src:  modelSource{Mode: catalogModeCluster, Models: models(4), Offline: map[string]int{offlineRig3: 1, offlineRig2: 1, offlineRig1: 1, offlineRig0: 1}},
			want: "offline (vllm-rig0, vllm-rig1, vllm-rig2 and 1 more)",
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
	if len(src.Models) != 3 || src.Offline[offlineRig0] != 1 || src.Offline[offlineRig1] != 1 || len(src.Offline) != 2 {
		t.Errorf("source = %d models, offline %v", len(src.Models), src.Offline)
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
	if err == nil || !strings.HasPrefix(err.Error(), "no model") || !strings.Contains(err.Error(), "that are offline (vllm-rig0, vllm-rig1)") {
		t.Fatalf("pick = %+v err %v, want a no-model error naming the offline servers", pick, err)
	}
}

func TestPickModelSkipsAnOfflineServerForAReadyOne(t *testing.T) {
	pick, err := pickWith(t, offlineServer(offlineRig0, candModel32), opServer(readyCPU, aiv1alpha1.ServerTypeVLLM, catEntryOf(selModel8, aiv1alpha1.SizeSmall)))
	if err != nil || !strings.Contains(pick.ModelID, selModel8) {
		t.Fatalf("pick = %+v err %v, want %s", pick, err, selModel8)
	}
}
