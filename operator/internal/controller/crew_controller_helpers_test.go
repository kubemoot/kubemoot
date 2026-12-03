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
	"reflect"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/netpol"
)

// newTestCrewReconciler creates a minimal CrewReconciler for testing pure helper methods.
// No real Kubernetes client is used — only the Scheme is needed for label building.
func newTestCrewReconciler() *CrewReconciler {
	return &CrewReconciler{
		Scheme: runtime.NewScheme(),
	}
}

func TestCrewGatewayName(t *testing.T) {
	r := newTestCrewReconciler()
	crew := &kubemootv1alpha1.Crew{
		ObjectMeta: metav1.ObjectMeta{Name: "my-crew"},
	}
	if got := r.gatewayName(crew); got != mootDoorGatewayName {
		t.Errorf("expected the Moot's door %s, got %s", mootDoorGatewayName, got)
	}
}

func TestCrewRbacName(t *testing.T) {
	r := newTestCrewReconciler()
	crew := &kubemootv1alpha1.Crew{
		ObjectMeta: metav1.ObjectMeta{Name: testCrewPilot, Namespace: testNamespaceA},
	}
	if got := r.rbacName(crew); got != "moot-team-a-door" {
		t.Errorf("expected moot-team-a-door, got %s", got)
	}
}

func TestCrewRbacName_TheSameCrewInTwoNamespacesDiffers(t *testing.T) {
	r := newTestCrewReconciler()
	a := &kubemootv1alpha1.Crew{ObjectMeta: metav1.ObjectMeta{Name: testCrewPilot, Namespace: testNamespaceA}}
	b := &kubemootv1alpha1.Crew{ObjectMeta: metav1.ObjectMeta{Name: testCrewPilot, Namespace: testNamespaceB}}
	if r.rbacName(a) == r.rbacName(b) {
		t.Errorf("cluster RBAC names collide: %s", r.rbacName(a))
	}
}

func TestDoorLabelsNameTheMootsDoor(t *testing.T) {
	r := newTestCrewReconciler()
	for _, name := range []string{testAlpha, testCrewName, "x"} {
		labels := r.buildLabels(&kubemootv1alpha1.Crew{ObjectMeta: metav1.ObjectMeta{Name: name}})
		want := map[string]string{
			labelName: mootDoorGatewayName, labelInstance: kubemootv1alpha1.MootName, labelManagedBy: managedByValue,
			labelComponent: "discussion-gateway", netpol.LabelMoot: netpol.MootDoorValue,
		}
		if !reflect.DeepEqual(labels, want) {
			t.Errorf("%s: labels = %v, want %v", name, labels, want)
		}
		if _, ok := labels[labelCrew]; ok {
			t.Errorf("%s: the door serves every crew, so it names none", name)
		}
	}
}
