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

// Package crdinstall proves the chart's CRDs install on the oldest Kubernetes Kubemoot supports.
// A newer API server estimates CEL rule cost more kindly or runs bigger budgets, so a CRD that
// installs on the newest release can be refused by the oldest one.
package crdinstall

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"

	"github.com/kubemoot/kubemoot/operator/internal/envtestauth"
)

// MinAssetsEnv names the directory of the kube-apiserver and etcd binaries at the minimum
// supported Kubernetes version. The Makefile fetches them with setup-envtest and sets it.
const MinAssetsEnv = "KUBEMOOT_MIN_K8S_ASSETS"

func TestChartCRDsInstallOnMinimumKubernetes(t *testing.T) {
	assets := os.Getenv(MinAssetsEnv)
	if assets == "" && os.Getenv("CI") != "" {
		t.Fatalf("%s is not set in CI: the short job must run this test against the minimum-version API server, never skip it", MinAssetsEnv)
	}
	if assets == "" {
		t.Skipf("%s is not set: run through 'make test-short' or 'make verify', which fetch the minimum-version API server", MinAssetsEnv)
	}
	env := &envtest.Environment{
		CRDDirectoryPaths:     []string{filepath.Join("..", "..", "chart", "kubemoot-operator", "crds")},
		ErrorIfCRDPathMissing: true,
		BinaryAssetsDirectory: assets,
	}
	envtestauth.Use(env)
	cfg, err := env.Start()
	if err != nil {
		t.Fatalf("the chart CRDs did not install on the minimum supported Kubernetes: %v", err)
	}
	t.Cleanup(func() {
		if err := env.Stop(); err != nil {
			t.Errorf("stopping the API server: %v", err)
		}
	})
	c, err := client.New(cfg, client.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range mootCases {
		t.Run(tc.name, func(t *testing.T) {
			moot := &unstructured.Unstructured{Object: map[string]any{
				"apiVersion": "kubemoot.ai/v1alpha1", "kind": "Moot",
				"metadata": map[string]any{"name": tc.mootName},
				"spec":     map[string]any{"namespacePattern": tc.pattern},
			}}
			err := c.Create(context.Background(), moot, client.DryRunAll)
			if (err == nil) != tc.admitted {
				t.Fatalf("Moot %q with pattern %q: admitted=%v, want %v (err %v)", tc.mootName, tc.pattern, err == nil, tc.admitted, err)
			}
		})
	}
}

const (
	pilot    = "pilot"
	prefixed = "km-*"
)

// mootCases keep the meaning of the Moot's root rules: the bounded form must admit and refuse
// exactly what the namespace the pattern resolves to would.
var mootCases = []struct {
	name, mootName, pattern string
	admitted                bool
}{
	{"name only", pilot, "*", true},
	{"prefixed", pilot, prefixed, true},
	{"resolves to 63", strings.Repeat("a", 60), prefixed, true},
	{"resolves to 64", strings.Repeat("a", 61), prefixed, false},
	{"pattern starts with hyphen", pilot, "-*", false},
	{"pattern ends with hyphen", pilot, "*-", false},
	{"name not a DNS label", "Pilot", "*", false},
	{"name ends with hyphen", "pilot-", "*", false},
	{"two stars", pilot, "*-*", false},
}
