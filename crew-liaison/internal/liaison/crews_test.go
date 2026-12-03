package liaison

import (
	"context"
	"strings"
	"testing"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func crew(name, ns string, discussion *kubemootv1alpha1.DiscussionConfig, ready bool) *kubemootv1alpha1.Crew {
	return &kubemootv1alpha1.Crew{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns},
		Spec:       kubemootv1alpha1.CrewSpec{Description: name + " crew", Discussion: discussion},
		Status:     kubemootv1alpha1.CrewStatus{Ready: ready},
	}
}

func TestK8sListerNeverListsACrewFromItsResourceAndNamesAMootNotMadeYet(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := kubemootv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(
		crew(testCrew, testCrew, nil, true),
		crew("pilot", "pilot", &kubemootv1alpha1.DiscussionConfig{Enabled: ptr.To(true)}, false),
	).Build()

	listing, err := NewLister(c, NewDoors(c), NewGateway().WithDoors(NewDoors(c))).List(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(listing.Crews) != 0 {
		t.Fatalf("a crew was listed from its resource, not its Moot's door: %+v", listing.Crews)
	}
	if len(listing.Unavailable) != 2 || !strings.Contains(listing.Unavailable[0], "has no Moot yet") {
		t.Fatalf("a namespace whose Moot is not there is reported unavailable: %v", listing.Unavailable)
	}
}

func TestFind(t *testing.T) {
	crews := []Crew{{Name: "a", Namespace: "x"}, {Name: "b", Namespace: "x"}, {Name: "b", Namespace: "y"}}
	if c, err := find(crews, "a", ""); err != nil || c.Namespace != "x" {
		t.Fatalf("unique: %v %+v", err, c)
	}
	if _, err := find(crews, "b", ""); err == nil {
		t.Fatal("ambiguous name accepted")
	}
	if c, err := find(crews, "b", "y"); err != nil || c.Namespace != "y" {
		t.Fatalf("namespaced: %v %+v", err, c)
	}
	if _, err := find(crews, "zzz", "x"); err == nil {
		t.Fatal("unknown name accepted")
	}
}
