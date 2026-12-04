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
	"errors"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/vectorstore"
)

const (
	vsTestNS     = "team-a"
	vsAdminName  = "pg-admin"
	vsAdminNS    = "kubemoot-system"
	vsTestEndpnt = "pg.db.svc:5432/vectors"
	vsSchemaA    = "kubemoot_team_a"
	vsAdminUser  = "pg-superuser"
)

// fakeVectorStores is a provider for tests of the controllers that need a namespace's
// vector store to exist and no database.
type fakeVectorStores struct{ err error }

func (f fakeVectorStores) Ensure(context.Context, string) error { return f.err }

// recordingAdmin records what the operator asked the database to provision.
type recordingAdmin struct {
	logins  []vectorstore.Login
	tenants []vectorstore.Tenant
	dropped []vectorstore.Tenant
	err     error
	dropErr error
}

func (a *recordingAdmin) Ensure(_ context.Context, l vectorstore.Login, t vectorstore.Tenant) error {
	a.logins, a.tenants = append(a.logins, l), append(a.tenants, t)
	return a.err
}

func (a *recordingAdmin) PutFingerprint(context.Context, vectorstore.Login, vectorstore.Tenant, vectorstore.Fingerprint) error {
	return nil
}

func (a *recordingAdmin) GetFingerprint(context.Context, vectorstore.Login, vectorstore.Tenant, string) (vectorstore.Fingerprint, bool, error) {
	return vectorstore.Fingerprint{}, false, nil
}

func (a *recordingAdmin) Drop(_ context.Context, l vectorstore.Login, t vectorstore.Tenant) error {
	a.dropped = append(a.dropped, t)
	return a.dropErr
}

func vsConfig(endpoint string) *ConfigCache {
	cache := NewConfigCache()
	cfg := &kubemootv1alpha1.KubemootConfig{}
	if endpoint != "" {
		cfg.Spec.VectorStore = &kubemootv1alpha1.VectorStoreSettings{
			Endpoint:       endpoint,
			AdminSecretRef: corev1.SecretReference{Name: vsAdminName, Namespace: vsAdminNS},
		}
	}
	cache.Update(cfg)
	return cache
}

func vsAdminSecret() *corev1.Secret {
	return &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: vsAdminName, Namespace: vsAdminNS},
		Data:       map[string][]byte{secretKeyUsername: []byte(vsAdminUser), secretKeyPassword: []byte("admin-pw")},
	}
}

func newStores(t *testing.T, endpoint string, objs ...client.Object) (*VectorStores, *recordingAdmin, client.Client) {
	t.Helper()
	c := fake.NewClientBuilder().WithScheme(rbacTestClient(t).Scheme()).WithObjects(objs...).Build()
	admin := &recordingAdmin{}
	return &VectorStores{Client: c, Config: vsConfig(endpoint), Admin: admin}, admin, c
}

func storeSecretOf(t *testing.T, c client.Client, ns string) *corev1.Secret {
	t.Helper()
	s := &corev1.Secret{}
	if err := c.Get(context.Background(), types.NamespacedName{Namespace: ns, Name: vectorStoreSecretName}, s); err != nil {
		t.Fatalf("the namespace has no vector store Secret: %v", err)
	}
	return s
}

func TestEnsureProvisionsASchemaAndRoleAsTheAdministrator(t *testing.T) {
	v, admin, _ := newStores(t, vsTestEndpnt, vsAdminSecret())

	if err := v.Ensure(context.Background(), vsTestNS); err != nil {
		t.Fatal(err)
	}

	if len(admin.tenants) != 1 || admin.tenants[0].Schema != vsSchemaA || admin.tenants[0].Role != vsSchemaA {
		t.Fatalf("tenants = %+v, want one schema and role %s", admin.tenants, vsSchemaA)
	}
	if l := admin.logins[0]; l.Username != vsAdminUser || l.Password != "admin-pw" || l.Endpoint.Host != "pg.db.svc" {
		t.Errorf("the operator provisioned as %+v, want the administrator of the setting", l)
	}
}

func TestEnsureWritesTheNamespaceSecretWithTheRolesLoginOnly(t *testing.T) {
	v, admin, c := newStores(t, vsTestEndpnt, vsAdminSecret())
	if err := v.Ensure(context.Background(), vsTestNS); err != nil {
		t.Fatal(err)
	}

	s := storeSecretOf(t, c, vsTestNS)
	want := map[string]string{
		secretKeyUsername: vsSchemaA, secretKeyStoreSchema: vsSchemaA, secretKeyStoreHost: "pg.db.svc",
		secretKeyStorePort: "5432", secretKeyStoreDatabase: "vectors",
	}
	for k, v := range want {
		if string(s.Data[k]) != v {
			t.Errorf("Secret key %s = %q, want %q", k, s.Data[k], v)
		}
	}
	if string(s.Data[secretKeyPassword]) != admin.tenants[0].Password || len(s.Data[secretKeyPassword]) < 16 {
		t.Error("the Secret does not hold the password the role was given")
	}
	if string(s.Data[secretKeyPassword]) == "admin-pw" {
		t.Error("the namespace Secret holds the administrator's password")
	}
}

func TestOnlyANamespaceWithoutASecretIsProvisionedFresh(t *testing.T) {
	v, admin, c := newStores(t, vsTestEndpnt, vsAdminSecret())
	if err := v.Ensure(context.Background(), vsTestNS); err != nil {
		t.Fatal(err)
	}
	if !admin.tenants[0].Fresh {
		t.Error("a namespace with no Secret is not Fresh, so a schema left by an earlier namespace of its name would be inherited")
	}
	v.Config = vsConfig("pg2.db.svc:5432/vectors")
	if err := v.Ensure(context.Background(), vsTestNS); err != nil {
		t.Fatal(err)
	}
	if admin.tenants[1].Fresh {
		t.Error("a namespace that has a Secret was provisioned Fresh: its schema, and its indexes, would be dropped")
	}
	_ = c
}

func TestTheSecretCarriesTheSSLModeAndAChangeOfItProvisionsAgain(t *testing.T) {
	v, admin, c := newStores(t, vsTestEndpnt, vsAdminSecret())
	if err := v.Ensure(context.Background(), vsTestNS); err != nil {
		t.Fatal(err)
	}
	if got := string(storeSecretOf(t, c, vsTestNS).Data[secretKeyStoreSSLMode]); got != vectorstore.DefaultSSLMode {
		t.Errorf("default sslmode = %q, want require", got)
	}
	if admin.logins[0].SSLMode != vectorstore.DefaultSSLMode {
		t.Errorf("the administrator connected with sslmode %q, want require", admin.logins[0].SSLMode)
	}
	v.Config.Update(&kubemootv1alpha1.KubemootConfig{Spec: kubemootv1alpha1.KubemootConfigSpec{VectorStore: &kubemootv1alpha1.VectorStoreSettings{
		Endpoint: vsTestEndpnt, SSLMode: "verify-full", AdminSecretRef: corev1.SecretReference{Name: vsAdminName, Namespace: vsAdminNS},
	}}})
	if err := v.Ensure(context.Background(), vsTestNS); err != nil {
		t.Fatal(err)
	}
	if got := string(storeSecretOf(t, c, vsTestNS).Data[secretKeyStoreSSLMode]); got != "verify-full" || len(admin.tenants) != 2 {
		t.Errorf("sslmode = %q after %d provisionings, want verify-full after 2", got, len(admin.tenants))
	}
}

func TestEveryStoreEnvVariableComesFromTheNamespaceSecret(t *testing.T) {
	for name, names := range map[string]storeEnvNames{"indexer": indexerStoreEnv, "python": pythonStoreEnv} {
		env := storeEnv(names)
		keys := map[string]bool{}
		for _, e := range env {
			ref := e.ValueFrom
			if e.Value != "" || ref == nil || ref.SecretKeyRef == nil || ref.SecretKeyRef.Name != vectorStoreSecretName {
				t.Errorf("%s: %s is not read from Secret %s: %+v", name, e.Name, vectorStoreSecretName, e)
			}
			keys[ref.SecretKeyRef.Key] = true
		}
		if len(env) != 7 || len(keys) != 7 {
			t.Errorf("%s: %d variables over %d Secret keys, want 7 over 7", name, len(env), len(keys))
		}
	}
}

func TestStoreEndpointIsNilWhenTheSettingIsMissingOrUnreadable(t *testing.T) {
	for endpoint, wantNil := range map[string]bool{"": true, "postgres://u:p@pg/db": true, "pg:5432/vectors": false} {
		r := &RAGSourceReconciler{ConfigCache: vsConfig(endpoint)}
		if got := r.storeEndpoint(); (got == nil) != wantNil {
			t.Errorf("endpoint %q: got %+v, want nil = %v", endpoint, got, wantNil)
		}
	}
	if got := (&RAGSourceReconciler{ConfigCache: vsConfig("pg")}).storeEndpoint(); got == nil || got.sslMode != vectorstore.DefaultSSLMode {
		t.Errorf("got %+v, want sslMode require by default", got)
	}
}

func TestEnsureDoesNotReachTheDatabaseWhenTheSecretIsCurrent(t *testing.T) {
	v, admin, _ := newStores(t, vsTestEndpnt, vsAdminSecret())
	for i := 0; i < 3; i++ {
		if err := v.Ensure(context.Background(), vsTestNS); err != nil {
			t.Fatal(err)
		}
	}
	if len(admin.tenants) != 1 {
		t.Errorf("the database was reached %d times, want once", len(admin.tenants))
	}
}

func TestEnsureProvisionsAgainWithTheSamePasswordWhenTheEndpointMoves(t *testing.T) {
	v, admin, c := newStores(t, vsTestEndpnt, vsAdminSecret())
	if err := v.Ensure(context.Background(), vsTestNS); err != nil {
		t.Fatal(err)
	}
	first := string(storeSecretOf(t, c, vsTestNS).Data[secretKeyPassword])

	v.Config = vsConfig("pg2.db.svc:5432/vectors")
	if err := v.Ensure(context.Background(), vsTestNS); err != nil {
		t.Fatal(err)
	}
	s := storeSecretOf(t, c, vsTestNS)
	if len(admin.tenants) != 2 || string(s.Data[secretKeyStoreHost]) != "pg2.db.svc" || string(s.Data[secretKeyPassword]) != first {
		t.Errorf("tenants = %d host = %s: want a second provisioning at the new host with the same password", len(admin.tenants), s.Data[secretKeyStoreHost])
	}
}

func TestASecretFromAnOlderProvisioningIsProvisionedAgainKeepingItsPassword(t *testing.T) {
	v, admin, c := newStores(t, vsTestEndpnt, vsAdminSecret())
	if err := v.Ensure(context.Background(), vsTestNS); err != nil {
		t.Fatal(err)
	}
	s := storeSecretOf(t, c, vsTestNS)
	first := string(s.Data[secretKeyPassword])
	delete(s.Data, secretKeyStoreProvision) // what an operator before the extensions wrote
	if err := c.Update(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	if err := v.Ensure(context.Background(), vsTestNS); err != nil {
		t.Fatal(err)
	}
	got := storeSecretOf(t, c, vsTestNS)
	if len(admin.tenants) != 2 || string(got.Data[secretKeyPassword]) != first ||
		string(got.Data[secretKeyStoreProvision]) != vectorstore.ProvisioningVersion {
		t.Errorf("tenants = %d: want the old Secret provisioned again with its password and the version recorded", len(admin.tenants))
	}
}

func TestEnsureGivesTwoNamespacesTwoSchemasAndTwoPasswords(t *testing.T) {
	v, admin, c := newStores(t, vsTestEndpnt, vsAdminSecret())
	for _, ns := range []string{"team-a", "team-b"} {
		if err := v.Ensure(context.Background(), ns); err != nil {
			t.Fatal(err)
		}
	}
	a, b := storeSecretOf(t, c, "team-a"), storeSecretOf(t, c, "team-b")
	if string(a.Data[secretKeyStoreSchema]) == string(b.Data[secretKeyStoreSchema]) || string(a.Data[secretKeyPassword]) == string(b.Data[secretKeyPassword]) {
		t.Error("two namespaces share a schema or a password")
	}
	if len(admin.tenants) != 2 {
		t.Errorf("tenants = %d, want 2", len(admin.tenants))
	}
}

func TestEnsureReportsWhatItCannotProvision(t *testing.T) {
	cases := map[string]struct {
		endpoint string
		objs     []client.Object
		admin    error
	}{
		"no setting":                {endpoint: ""},
		"endpoint with credentials": {endpoint: "postgres://u:p@pg/db", objs: []client.Object{vsAdminSecret()}},
		"missing administrator":     {endpoint: vsTestEndpnt},
		"administrator lacks a key": {endpoint: vsTestEndpnt, objs: []client.Object{&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: vsAdminName, Namespace: vsAdminNS}}}},
		"the database refuses":      {endpoint: vsTestEndpnt, objs: []client.Object{vsAdminSecret()}, admin: errors.New("no pgvector")},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			v, admin, cli := newStores(t, c.endpoint, c.objs...)
			admin.err = c.admin
			if err := v.Ensure(context.Background(), vsTestNS); err == nil {
				t.Fatal("Ensure succeeded")
			}
			if err := cli.Get(context.Background(), types.NamespacedName{Namespace: vsTestNS, Name: vectorStoreSecretName}, &corev1.Secret{}); err == nil {
				t.Error("a Secret was written for a store that was not provisioned")
			}
		})
	}
}

func TestAReconcilerWithoutAProviderReportsNoVectorStore(t *testing.T) {
	if err := ensureVectorStore(context.Background(), nil, vsTestNS); !errors.Is(err, errVectorStoreNotConfigured) {
		t.Errorf("got %v, want errVectorStoreNotConfigured", err)
	}
}
