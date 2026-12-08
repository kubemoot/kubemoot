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

package fitnessscript

import (
	"strings"
	"testing"
	"time"
)

const (
	wantClusterScoped = "cluster-scoped"
	wantNotFixture    = "not a fixture kind"
)

const imageDigest = "sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec"

const deployment = `    APPLY
      apiVersion: apps/v1
      kind: Deployment
      metadata:
        name: web
      spec:
        replicas: 1
`

// scenarioWith wraps a SETUP body in a scenario with a question and a gate.
func scenarioWith(setup string) string {
	return `DESCRIPTION a diagnosis scenario
DEFINE CONST QUESTION AS "Which workload in ${SANDBOX} is failing?"
SETUP
` + setup + `
ASSERT(synthesis CONTAINS "web")
`
}

func TestSetup_ValidTwoStepSequence(t *testing.T) {
	ft := ParseFitnessTest(scenarioWith(`  STEP healthy
` + deployment + `    WAIT Deployment/web FOR Available=True
  STEP breaking-change
` + deployment + `    WAIT Pod -l app=web,rev=broken FOR Ready=False TIMEOUT 3m
`))
	if ft.SetupErr != nil {
		t.Fatalf("a valid setup is refused: %v", ft.SetupErr)
	}
	if len(ft.Setup) != 4 {
		t.Fatalf("want 4 operations (apply, wait, apply, wait), got %d", len(ft.Setup))
	}
	assertApplyOfWeb(t, ft.Setup[0])
	assertDefaultWait(t, ft.Setup[1])
	assertSelectorWait(t, ft.Setup[3])
	// The rest of the scenario still parses: the setup block does not swallow it.
	if ft.Constants["QUESTION"] != "Which workload in ${SANDBOX} is failing?" || len(ft.Assertions) != 1 {
		t.Errorf("the scenario around the setup was lost: %+v", ft.Constants)
	}
}

func assertApplyOfWeb(t *testing.T, apply SetupOp) {
	t.Helper()
	if apply.Kind != SetupApply || apply.Step != "healthy" || apply.Manifests[0].Kind != "Deployment" || apply.Manifests[0].Name != "web" {
		t.Errorf("first operation is not the apply of Deployment/web: %+v", apply)
	}
}

func assertDefaultWait(t *testing.T, wait SetupOp) {
	t.Helper()
	if wait.Kind != SetupWaitFor || wait.Wait.Name != "web" || wait.Wait.ConditionType != "Available" ||
		wait.Wait.ConditionStatus != "True" || wait.Wait.Timeout != DefaultSetupTimeout {
		t.Errorf("second operation is not the default-timeout wait for Available=True: %+v", wait.Wait)
	}
}

func assertSelectorWait(t *testing.T, sel SetupOp) {
	t.Helper()
	if sel.Step != "breaking-change" || sel.Wait.Selector != "app=web,rev=broken" || sel.Wait.Kind != "Pod" ||
		sel.Wait.ConditionStatus != "False" || sel.Wait.Timeout != 3*time.Minute {
		t.Errorf("fourth operation is not the selector wait for Ready=False within 3m: %+v", sel.Wait)
	}
}

func TestSetup_MultiDocumentApplyAndSandboxNamespace(t *testing.T) {
	ft := ParseFitnessTest(scenarioWith(`  STEP world
    APPLY
      apiVersion: v1
      kind: ConfigMap
      metadata:
        name: cfg
        namespace: ${SANDBOX}
      ---
      apiVersion: v1
      kind: Service
      metadata:
        name: web
`))
	if ft.SetupErr != nil {
		t.Fatalf("manifests in the sandbox placeholder namespace are refused: %v", ft.SetupErr)
	}
	if got := len(ft.Setup[0].Manifests); got != 2 {
		t.Fatalf("want 2 manifests from the two documents, got %d", got)
	}
	if !strings.Contains(ft.Setup[0].Manifests[0].Raw, "namespace: ${SANDBOX}") {
		t.Error("the raw manifest must keep the placeholder for the operator to expand")
	}
}

func TestSetup_NoSetupIsNotAnError(t *testing.T) {
	ft := ParseFitnessTest("DESCRIPTION plain\nDEFINE CONST QUESTION AS \"hi\"\nASSERT(synthesis non-empty)\n")
	if ft.SetupErr != nil || len(ft.Setup) != 0 {
		t.Fatalf("a scenario with no SETUP has no setup and no error: %+v %v", ft.Setup, ft.SetupErr)
	}
}

func TestSetup_PlaceholderWithoutSetupIsRefused(t *testing.T) {
	ft := ParseFitnessTest("DESCRIPTION x\nDEFINE CONST QUESTION AS \"what is in ${SANDBOX}?\"\n")
	if ft.SetupErr == nil || !strings.Contains(ft.SetupErr.Error(), "declares no SETUP") {
		t.Fatalf("the placeholder with no SETUP must be refused, got %v", ft.SetupErr)
	}
}

func TestSetup_Refused(t *testing.T) {
	cases := []struct {
		name, setup, want string
	}{
		{"cross-namespace", "  STEP a\n    APPLY\n      apiVersion: v1\n      kind: ConfigMap\n      metadata:\n        name: x\n        namespace: kube-system\n",
			`names namespace "kube-system"`},
		{"cluster-scoped namespace", "  STEP a\n    APPLY\n      apiVersion: v1\n      kind: Namespace\n      metadata:\n        name: other\n",
			wantClusterScoped},
		{"cluster-scoped role", "  STEP a\n    APPLY\n      apiVersion: rbac.authorization.k8s.io/v1\n      kind: ClusterRole\n      metadata:\n        name: x\n",
			wantClusterScoped},
		{"secret is not a fixture", "  STEP a\n    APPLY\n      apiVersion: v1\n      kind: Secret\n      metadata:\n        name: x\n",
			wantNotFixture},
		{"rbac is not a fixture", "  STEP a\n    APPLY\n      apiVersion: rbac.authorization.k8s.io/v1\n      kind: RoleBinding\n      metadata:\n        name: x\n",
			wantNotFixture},
		{"wrong apiVersion", "  STEP a\n    APPLY\n      apiVersion: apps/v1beta1\n      kind: Deployment\n      metadata:\n        name: x\n",
			"uses apiVersion apps/v1beta1"},
		{"no name", "  STEP a\n    APPLY\n      apiVersion: v1\n      kind: ConfigMap\n      metadata:\n        generateName: x-\n",
			"needs metadata.name"},
		{"no kind", "  STEP a\n    APPLY\n      metadata:\n        name: x\n", "needs apiVersion and kind"},
		{"not yaml", "  STEP a\n    APPLY\n      - [unclosed\n", "not valid YAML"},
		{"empty apply", "  STEP a\n    APPLY\n    WAIT Pod/x FOR Ready=True\n", "holds no manifest"},
		{"wait on a cluster-scoped kind", "  STEP a\n    WAIT Node/n1 FOR Ready=True\n", wantClusterScoped},
		{"wait on another kind", "  STEP a\n    WAIT Secret/s FOR Ready=True\n", wantNotFixture},
		{"wait without condition", "  STEP a\n    WAIT Pod/x\n", "expected WAIT"},
		{"wait bad status", "  STEP a\n    WAIT Pod/x FOR Ready=Maybe\n", "True, False or Unknown"},
		{"wait bad timeout", "  STEP a\n    WAIT Pod/x FOR Ready=True TIMEOUT 2h\n", "from 1s to"},
		{"wait trailing words", "  STEP a\n    WAIT Pod/x FOR Ready=True SOON\n", "only TIMEOUT"},
		{"wait without selector", "  STEP a\n    WAIT Pod FOR Ready=True\n", "expected <Kind>/<name> or <Kind> -l"},
		{"operation outside a step", "  APPLY\n", "expected STEP"},
		{"duplicate step", "  STEP a\n    WAIT Pod/x FOR Ready=True\n  STEP a\n    WAIT Pod/x FOR Ready=True\n", "declared twice"},
		{"bad step name", "  STEP a b\n    WAIT Pod/x FOR Ready=True\n", "step name"},
		{"unknown operation", "  STEP a\n    SLEEP 10\n", "expected APPLY or WAIT"},
		{"tab", "  STEP a\n\tWAIT Pod/x FOR Ready=True\n", "a tab"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ft := ParseFitnessTest(scenarioWith(c.setup))
			if ft.SetupErr == nil {
				t.Fatalf("the setup must be refused, got ops %+v", ft.Setup)
			}
			if !strings.Contains(ft.SetupErr.Error(), c.want) {
				t.Errorf("refusal %q does not say %q", ft.SetupErr, c.want)
			}
		})
	}
}

func TestSetup_EmptyBlockIsRefused(t *testing.T) {
	ft := ParseFitnessTest("DESCRIPTION x\nSETUP\nASSERT(synthesis non-empty)\n")
	if ft.SetupErr == nil || !strings.Contains(ft.SetupErr.Error(), "no operation") {
		t.Fatalf("an empty SETUP must be refused, got %v", ft.SetupErr)
	}
}

func TestSetup_TooManySteps(t *testing.T) {
	var b strings.Builder
	for i := 0; i <= maxSetupSteps; i++ {
		b.WriteString("  STEP s")
		b.WriteString(strings.Repeat("x", i+1))
		b.WriteString("\n    WAIT Pod/x FOR Ready=True\n")
	}
	ft := ParseFitnessTest(scenarioWith(b.String()))
	if ft.SetupErr == nil || !strings.Contains(ft.SetupErr.Error(), "more than 16 steps") {
		t.Fatalf("more steps than the limit must be refused, got %v", ft.SetupErr)
	}
}

func TestSetup_AllowlistHoldsNoAccessGrantingKind(t *testing.T) {
	for _, k := range []string{"Secret", "Role", "RoleBinding", "ClusterRole", "ClusterRoleBinding", "ServiceAccount", "Namespace", "Node"} {
		if _, ok := FixtureAPIVersion(k); ok {
			t.Errorf("%s must never be a fixture kind", k)
		}
	}
	if len(FixtureKinds()) == 0 || FixtureKinds()[0] != "ConfigMap" {
		t.Errorf("the allowlist is sorted and not empty: %v", FixtureKinds())
	}
}

func TestSetup_ExpandSandboxAndDescribe(t *testing.T) {
	if got := ExpandSandbox("in ${SANDBOX} and ${SANDBOX}", "fx-1"); got != "in fx-1 and fx-1" {
		t.Errorf("expand = %q", got)
	}
	ft := ParseFitnessTest(scenarioWith("  STEP a\n" + deployment + "    WAIT Pod -l app=web FOR Ready=False\n"))
	if d := ft.Setup[0].Describe(); d != "apply Deployment/web" {
		t.Errorf("apply description = %q", d)
	}
	if d := ft.Setup[1].Describe(); d != "wait for Pod -l app=web Ready=False" {
		t.Errorf("wait description = %q", d)
	}
}

func TestSetup_SettingsAfterTheBlockStillParse(t *testing.T) {
	ft := ParseFitnessTest(`DESCRIPTION x
SETUP
  STEP a
    WAIT Pod/x FOR Ready=True
# a comment at column 0 does not end the block

DEFINE CONST QUESTION AS "q"
`)
	if ft.SetupErr != nil || ft.Constants["QUESTION"] != "q" {
		t.Fatalf("the constant after the block is lost: %v %v", ft.SetupErr, ft.Constants)
	}
}

func TestSetup_SeparatorWithACommentSplitsDocuments(t *testing.T) {
	ft := ParseFitnessTest(scenarioWith(`  STEP world
    APPLY
      apiVersion: v1
      kind: ConfigMap
      metadata:
        name: one
      --- # the second object
      apiVersion: v1
      kind: ConfigMap
      metadata:
        name: two
`))
	if ft.SetupErr != nil || len(ft.Setup[0].Manifests) != 2 {
		t.Fatalf("a --- line with a comment separates documents: %v %+v", ft.SetupErr, ft.Setup)
	}
}

func TestSetup_RefusesFinalizersAndOwnerReferences(t *testing.T) {
	for _, field := range []string{"finalizers: [example.com/hold]", "ownerReferences: [{apiVersion: v1, kind: Pod, name: p, uid: u}]"} {
		ft := ParseFitnessTest(scenarioWith("  STEP a\n    APPLY\n      apiVersion: v1\n      kind: ConfigMap\n      metadata:\n        name: x\n        " + field + "\n"))
		if ft.SetupErr == nil || !strings.Contains(ft.SetupErr.Error(), "finalizers or metadata.ownerReferences") {
			t.Errorf("%s must be refused: %v", field, ft.SetupErr)
		}
	}
}

func podWithImage(image string) string {
	return "  STEP a\n    APPLY\n      apiVersion: v1\n      kind: Pod\n      metadata:\n        name: p\n      spec:\n" +
		"        initContainers:\n          - {name: i, image: \"" + image + "\"}\n        containers:\n          - {name: c, image: x@" + imageDigest + "}\n"
}

func TestSetup_ImageMustBePinnedByDigest(t *testing.T) {
	for _, image := range []string{"busybox", "busybox:1.37", "busybox@sha256:abc", "busybox:1.37@sha256:" + strings.Repeat("g", 64), ""} {
		ft := ParseFitnessTest(scenarioWith(podWithImage(image)))
		if ft.SetupErr == nil || !strings.Contains(ft.SetupErr.Error(), "not pinned by digest") {
			t.Errorf("image %q must be refused: %v", image, ft.SetupErr)
		}
	}
	if ft := ParseFitnessTest(scenarioWith(podWithImage("busybox:1.37@" + imageDigest))); ft.SetupErr != nil {
		t.Errorf("a digest-pinned image, even with a tag, is accepted: %v", ft.SetupErr)
	}
}

func TestSetup_ImageInANestedTemplateMustBePinned(t *testing.T) {
	cron := "  STEP a\n    APPLY\n      apiVersion: batch/v1\n      kind: CronJob\n      metadata:\n        name: c\n      spec:\n" +
		"        jobTemplate:\n          spec:\n            template:\n              spec:\n                containers:\n                  - {name: c, image: busybox:1.37}\n"
	if ft := ParseFitnessTest(scenarioWith(cron)); ft.SetupErr == nil || !strings.Contains(ft.SetupErr.Error(), "not pinned by digest") {
		t.Errorf("an unpinned image under a CronJob's job template must be refused: %v", ft.SetupErr)
	}
}

func TestSetup_ImageKeyInAConfigMapIsText(t *testing.T) {
	cm := "  STEP a\n    APPLY\n      apiVersion: v1\n      kind: ConfigMap\n      metadata:\n        name: c\n" +
		"      data:\n        image: busybox:latest\n        spec: |\n          containers:\n            - image: nginx\n"
	if ft := ParseFitnessTest(scenarioWith(cm)); ft.SetupErr != nil {
		t.Errorf("an image key in a ConfigMap's data is not a container image: %v", ft.SetupErr)
	}
}
