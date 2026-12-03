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
	"net/url"
	"os"
	"strconv"

	"github.com/jackc/pgx/v5"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	aiv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/vectorstore"
)

// The namespace's corner of the vector store, against a real API server and a real PostgreSQL
// with pgvector (KUBEMOOT_TEST_DATABASE_URL names it by its administrator's URL; CI runs a
// service container, and the specs skip without one).
var _ = Describe("Vector store cleanup", func() {
	const ns = "vs-cleanup-a"
	var (
		admin    *pgx.Conn
		stores   *VectorStores
		cleanup  *VectorStoreCleanupReconciler
		reconcil *RAGSourceReconciler
		schema   = vectorStoreSchema(ns)
	)

	exists := func(query string) bool {
		var n int
		Expect(admin.QueryRow(ctx, query, schema).Scan(&n)).To(Succeed())
		return n > 0
	}
	schemaExists := func() bool { return exists("SELECT count(*) FROM pg_namespace WHERE nspname = $1") }
	roleExists := func() bool { return exists("SELECT count(*) FROM pg_roles WHERE rolname = $1") }

	newRAGSource := func(name string) *aiv1alpha1.RAGSource {
		rs := &aiv1alpha1.RAGSource{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns, Finalizers: []string{ragSourceFinalizer}},
			Spec: aiv1alpha1.RAGSourceSpec{
				Source:            aiv1alpha1.SourceConfig{Type: aiv1alpha1.RAGSourceTypeURL},
				EmbeddingModelRef: fpModelName,
			},
		}
		Expect(k8sClient.Create(ctx, rs)).To(Succeed())
		return rs
	}

	deleteAndReconcile := func(rs *aiv1alpha1.RAGSource) {
		Expect(k8sClient.Delete(ctx, rs)).To(Succeed())
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(rs), rs)).To(Succeed())
		_, err := reconcil.handleDeletion(ctx, rs)
		Expect(err).NotTo(HaveOccurred())
	}

	reconcileSecret := func() {
		_, err := cleanup.Reconcile(ctx, ctrl.Request{NamespacedName: client.ObjectKey{Namespace: ns, Name: vectorStoreSecretName}})
		Expect(err).NotTo(HaveOccurred())
	}

	BeforeEach(func() {
		raw := os.Getenv("KUBEMOOT_TEST_DATABASE_URL")
		if raw == "" {
			Skip("KUBEMOOT_TEST_DATABASE_URL is not set")
		}
		u, err := url.Parse(raw)
		Expect(err).NotTo(HaveOccurred())
		pass, _ := u.User.Password()
		port, _ := strconv.Atoi(u.Port())
		query := u.Query()
		query.Set("sslmode", "disable")
		u.RawQuery = query.Encode()
		admin, err = pgx.Connect(ctx, u.String())
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(func() { _ = admin.Close(ctx) })

		Expect(client.IgnoreAlreadyExists(k8sClient.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}}))).To(Succeed())
		Expect(client.IgnoreAlreadyExists(k8sClient.Create(ctx, &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: vsAdminName, Namespace: ns},
			StringData: map[string]string{secretKeyUsername: u.User.Username(), secretKeyPassword: pass},
		}))).To(Succeed())

		cache := NewConfigCache()
		cache.Update(&aiv1alpha1.KubemootConfig{Spec: aiv1alpha1.KubemootConfigSpec{VectorStore: &aiv1alpha1.VectorStoreSettings{
			Endpoint:       vectorstore.Endpoint{Host: u.Hostname(), Port: port, Database: u.Path[1:]}.String(),
			SSLMode:        "disable",
			AdminSecretRef: corev1.SecretReference{Name: vsAdminName, Namespace: ns},
		}}})
		stores = &VectorStores{Client: k8sClient, Config: cache, Admin: vectorstore.PGAdmin{}}
		cleanup = &VectorStoreCleanupReconciler{Client: k8sClient, Stores: stores}
		reconcil = &RAGSourceReconciler{Client: k8sClient, Scheme: scheme.Scheme, ConfigCache: cache, VectorStores: stores}

		DeferCleanup(func() {
			_, _ = admin.Exec(ctx, "DROP SCHEMA IF EXISTS "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
			_, _ = admin.Exec(ctx, "DROP ROLE IF EXISTS "+pgx.Identifier{schema}.Sanitize())
		})
	})

	It("keeps the schema while one RAGSource is left and drops it with the last", func() {
		first, second := newRAGSource("docs-a"), newRAGSource("docs-b")
		Expect(stores.Ensure(ctx, ns)).To(Succeed())
		Expect(schemaExists()).To(BeTrue())
		Expect(roleExists()).To(BeTrue())

		deleteAndReconcile(first)
		secret := &corev1.Secret{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: ns, Name: vectorStoreSecretName}, secret)).To(Succeed())
		Expect(secret.DeletionTimestamp.IsZero()).To(BeTrue(), "one RAGSource is left, so the Secret stays")
		Expect(schemaExists()).To(BeTrue())
		Expect(roleExists()).To(BeTrue())

		deleteAndReconcile(second)
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: ns, Name: vectorStoreSecretName}, secret)).To(Succeed())
		Expect(secret.DeletionTimestamp.IsZero()).To(BeFalse(), "the last RAGSource is gone, so the Secret is being deleted")
		Expect(schemaExists()).To(BeTrue(), "the finalizer holds the Secret until the schema is dropped")

		reconcileSecret()
		Expect(schemaExists()).To(BeFalse())
		Expect(roleExists()).To(BeFalse())
		Expect(client.IgnoreNotFound(k8sClient.Get(ctx, client.ObjectKey{Namespace: ns, Name: vectorStoreSecretName}, secret))).To(Succeed())
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: ns, Name: vectorStoreSecretName}, secret)).NotTo(Succeed())
	})

	It("drops the schema when the Secret is deleted with its namespace", func() {
		Expect(stores.Ensure(ctx, ns)).To(Succeed())
		secret := &corev1.Secret{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: ns, Name: vectorStoreSecretName}, secret)).To(Succeed())

		Expect(k8sClient.Delete(ctx, secret)).To(Succeed())
		reconcileSecret()

		Expect(schemaExists()).To(BeFalse())
		Expect(roleExists()).To(BeFalse())
	})
})
