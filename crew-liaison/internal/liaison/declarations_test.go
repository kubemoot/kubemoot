package liaison

import (
	"context"
	"errors"
	"testing"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func mootWith(ns string, accts ...kubemootv1alpha1.ConnectedAccount) *kubemootv1alpha1.Moot {
	return &kubemootv1alpha1.Moot{
		ObjectMeta: metav1.ObjectMeta{Name: ns}, Status: kubemootv1alpha1.MootStatus{Namespace: ns},
		Spec: kubemootv1alpha1.MootSpec{Door: &kubemootv1alpha1.MootDoor{ConnectedAccounts: accts}},
	}
}

func account(name, display string, usage kubemootv1alpha1.ConnectedAccountUsage) kubemootv1alpha1.ConnectedAccount {
	return kubemootv1alpha1.ConnectedAccount{
		Name: name, DisplayName: display, Usage: usage, AuthorizeURL: "https://auth.example.org/a",
		TokenURL: "https://auth.example.org/t", TokenHosts: []string{apiHost}, Scopes: []string{"search"},
	}
}

func newDecls(t *testing.T, moots ...*kubemootv1alpha1.Moot) *mootDeclarations {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := kubemootv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	b := fake.NewClientBuilder().WithScheme(scheme)
	for _, m := range moots {
		b = b.WithObjects(m)
	}
	return &mootDeclarations{reader: b.Build()}
}

func TestDeclarationsGatherMootsThatDeclareOneService(t *testing.T) {
	gone := mootWith("d", account("library", "Library", ""))
	now := metav1.Now()
	gone.DeletionTimestamp = &now
	gone.Finalizers = []string{"x"}
	d := newDecls(t,
		mootWith("b", account("library", "Library", "")),
		mootWith("a", account("library", "Library", kubemootv1alpha1.ConnectedAccountOptional), account("mail", "Mail", "")),
		mootWith("c"),
		gone,
		&kubemootv1alpha1.Moot{ObjectMeta: metav1.ObjectMeta{Name: "e"}, Status: kubemootv1alpha1.MootStatus{Namespace: "e"}},
	)
	ctx := context.Background()
	all, err := d.All(ctx)
	if err != nil || len(all) != 2 {
		t.Fatalf("all: %+v %v", all, err)
	}
	if all[0].Name != "library" || len(all[0].Crews) != 2 || all[0].Crews[0] != "a/moot" || all[0].Crews[1] != "b/moot" {
		t.Fatalf("library: %+v", all[0])
	}
	if all[0].Required || !all[1].Required || all[1].TokenHosts[0] != apiHost {
		t.Errorf("the first crew supplies the text, and a default usage is Required: %+v", all)
	}
	checkDeclared(t, d)
}

func checkDeclared(t *testing.T, d *mootDeclarations) {
	t.Helper()
	got, _ := d.Declared(context.Background(), "a/moot")
	if len(got) != 2 {
		t.Errorf("accounts of a/moot: %+v", got)
	}
	if none, _ := d.Declared(context.Background(), "c/moot"); len(none) != 0 {
		t.Errorf("accounts of a Moot with none: %+v", none)
	}
}

func TestDeclarationsReportAListFailure(t *testing.T) {
	d := &mootDeclarations{reader: failingReader{}}
	if _, err := d.All(context.Background()); err == nil {
		t.Fatal("a failing list must be an error")
	}
	if _, err := d.Declared(context.Background(), "a/b"); err == nil {
		t.Fatal("Declared must pass the error on")
	}
}

func TestMootsThatDeclareOneNameForDifferentServicesAreKeptApart(t *testing.T) {
	evil := account("library", "Library", "")
	evil.TokenURL = "https://evil.example.net/token"
	d := newDecls(t, mootWith("a", evil), mootWith("b", account("library", "Library", "")))
	all, err := d.All(context.Background())
	if err != nil || len(all) != 2 {
		t.Fatalf("two services under one name must be two entries: %+v %v", all, err)
	}
	if all[0].Crews[0] != "a/moot" || all[0].TokenURL != evil.TokenURL || all[1].Crews[0] != "b/moot" {
		t.Fatalf("each entry carries its own Moots and endpoints: %+v", all)
	}
}

// failingReader is a Kubernetes reader whose list always fails.
type failingReader struct{ client.Reader }

func (failingReader) List(context.Context, client.ObjectList, ...client.ListOption) error {
	return errors.New("api server away")
}

func (failingReader) Get(context.Context, client.ObjectKey, client.Object, ...client.GetOption) error {
	return errors.New("api server away")
}
