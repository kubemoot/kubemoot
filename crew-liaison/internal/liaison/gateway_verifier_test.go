package liaison

import (
	"context"
	"errors"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const (
	gwNS    = "ns"
	gwSA    = "moot-door"
	mootUID = types.UID("moot-uid-1")
)

func ownedBy(kind, name string, uid types.UID) []metav1.OwnerReference {
	return []metav1.OwnerReference{{
		APIVersion: kubemootv1alpha1.GroupVersion.String(), Kind: kind, Name: name, UID: uid, Controller: ptr.To(true),
	}}
}

func gatewayCluster(t *testing.T, objs ...client.Object) client.Reader {
	t.Helper()
	scheme := runtime.NewScheme()
	_ = corev1.AddToScheme(scheme)
	_ = kubemootv1alpha1.AddToScheme(scheme)
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).Build()
}

func mootObject() *kubemootv1alpha1.Moot {
	return &kubemootv1alpha1.Moot{ObjectMeta: metav1.ObjectMeta{Name: mootName, UID: mootUID}, Status: kubemootv1alpha1.MootStatus{Namespace: gwNS}}
}

func serviceAccount(name string, owners []metav1.OwnerReference) *corev1.ServiceAccount {
	return &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Namespace: gwNS, Name: name, OwnerReferences: owners}}
}

func TestOnlyTheServiceAccountTheOperatorMadeForTheMootIsItsDoor(t *testing.T) {
	made := ownedBy("Moot", mootName, mootUID)
	cases := map[string]struct {
		objs []client.Object
		want bool
	}{
		"made by the operator for the Moot": {[]client.Object{mootObject(), serviceAccount(gwSA, made)}, true},
		"created by hand, no owner":         {[]client.Object{mootObject(), serviceAccount(gwSA, nil)}, false},
		"owned by a crew":                   {[]client.Object{mootObject(), serviceAccount(gwSA, ownedBy("Crew", "guide", mootUID))}, false},
		"owned by a Moot that was replaced": {[]client.Object{mootObject(), serviceAccount(gwSA, ownedBy("Moot", mootName, "old-uid"))}, false},
		"the Moot does not exist":           {[]client.Object{serviceAccount(gwSA, made)}, false},
		"the Moot owns another namespace": {[]client.Object{&kubemootv1alpha1.Moot{ObjectMeta: metav1.ObjectMeta{Name: mootName, UID: mootUID},
			Status: kubemootv1alpha1.MootStatus{Namespace: "elsewhere"}}, serviceAccount(gwSA, made)}, false},
		"the ServiceAccount does not exist": {[]client.Object{mootObject()}, false},
		"owner is not a controller kind": {[]client.Object{mootObject(), serviceAccount(gwSA, []metav1.OwnerReference{{
			APIVersion: "v1", Kind: "ConfigMap", Name: mootName, UID: mootUID, Controller: ptr.To(true)}})}, false},
		"owner is not the controller": {[]client.Object{mootObject(), serviceAccount(gwSA, []metav1.OwnerReference{{
			APIVersion: kubemootv1alpha1.GroupVersion.String(), Kind: "Moot", Name: mootName, UID: mootUID}})}, false},
		"a crew's old gateway account": {[]client.Object{mootObject(), serviceAccount("guide-discussion", made)}, false},
	}
	for name, c := range cases {
		sa := gwSA
		if name == "a crew's old gateway account" {
			sa = "guide-discussion"
		}
		got, err := NewGatewayVerifier(gatewayCluster(t, c.objs...)).Verify(context.Background(), gwNS, sa)
		if err != nil || got != c.want {
			t.Errorf("%s: %v %v, want %v", name, got, err, c.want)
		}
	}
}

func TestAReadFailureIsAnErrorNotANo(t *testing.T) {
	if _, err := NewGatewayVerifier(failingReader{}).Verify(context.Background(), gwNS, gwSA); err == nil {
		t.Fatal("a failing read must be an error")
	}
	// A failing read of the Moot, after the ServiceAccount was found.
	r := gatewayCluster(t, serviceAccount(gwSA, ownedBy("Moot", mootName, mootUID)))
	if _, err := NewGatewayVerifier(mootReadFails{r}).Verify(context.Background(), gwNS, gwSA); err == nil {
		t.Fatal("a failing Moot read must be an error")
	}
}

type mootReadFails struct{ client.Reader }

func (c mootReadFails) Get(ctx context.Context, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
	if _, isMoot := obj.(*kubemootv1alpha1.Moot); isMoot {
		return errors.New("api away")
	}
	return c.Reader.Get(ctx, key, obj, opts...)
}
