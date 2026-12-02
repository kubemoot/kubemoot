package controller

import (
	"context"
	"errors"
	"testing"

	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

func TestTheServiceThatServesACrewIsTheMootsDoorOrItsOwnGateway(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = kubemootv1alpha1.AddToScheme(scheme)
	ctx := context.Background()

	with := fake.NewClientBuilder().WithScheme(scheme).WithObjects(mootWithAccess("ns", nil)).Build()
	if got, err := doorHost(ctx, with, "ns", "pilot"); err != nil || got != mootDoorGatewayName {
		t.Errorf("with a Moot: %q %v", got, err)
	}
	without := fake.NewClientBuilder().WithScheme(scheme).Build()
	if got, err := doorHost(ctx, without, "ns", "pilot"); err != nil || got != gwTestName {
		t.Errorf("without a Moot: %q %v", got, err)
	}
	boom := errors.New("unavailable")
	failing := fake.NewClientBuilder().WithScheme(scheme).WithInterceptorFuncs(interceptor.Funcs{
		Get: func(context.Context, client.WithWatch, client.ObjectKey, client.Object, ...client.GetOption) error {
			return boom
		},
	}).Build()
	if got, err := doorHost(ctx, failing, "ns", "pilot"); !errors.Is(err, boom) || got != "" {
		t.Errorf("a failed read must not be read as no Moot: %q %v", got, err)
	}
}
