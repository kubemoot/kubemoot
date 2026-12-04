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

// vectorstore_access.go gives every namespace its own corner of the installation's
// vector store. The installation names one PostgreSQL (KubemootConfig spec.vectorStore).
// The operator alone holds its administrator login. For a namespace that has RAGSources
// or a gateway tool index it provisions a schema and a role that owns only that schema,
// and writes the role's login in a Secret in the namespace. Indexer Jobs and query
// services get that Secret and nothing else, so a crew chooses no store and no pod
// of one namespace can read the vectors of another.
package controller

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/vectorstore"
)

const (
	// vectorStoreSecretName is the Secret the operator writes in every namespace that uses
	// the vector store: the namespace role's login and where to reach its schema.
	vectorStoreSecretName = "kubemoot-vectorstore"
	// The keys of that Secret. The username and password keys are the same ones every
	// credentials Secret of the operator uses.
	secretKeyStoreHost     = "host"
	secretKeyStorePort     = "port"
	secretKeyStoreDatabase = "database"
	secretKeyStoreSchema   = "schema"
	secretKeyStoreSSLMode  = "sslmode"
	// secretKeyStoreProvision records what provisioning the namespace's login came from, so a
	// Secret made by an older operator is provisioned again (the extensions it lacked).
	secretKeyStoreProvision = "provisioning"
	// vectorStoreFinalizer keeps the namespace's Secret until its schema and role are dropped,
	// so cleanup also happens when the whole namespace is deleted.
	vectorStoreFinalizer = "kubemoot.ai/vectorstore-cleanup"
	// storePasswordBytes is the entropy of a generated role password.
	storePasswordBytes = 24
)

// errVectorStoreNotConfigured says the installation has no vector store setting.
var errVectorStoreNotConfigured = errors.New("the installation has no vector store: set KubemootConfig spec.vectorStore (a PostgreSQL with the pgvector extension and an administrator Secret)")

// componentVectorStore labels the namespace's vector store Secret.
const componentVectorStore = "vectorstore"

// VectorStoreProvider makes a namespace's schema, role and Secret exist. A reconciler
// without one reports the vector store as not configured.
type VectorStoreProvider interface {
	Ensure(ctx context.Context, namespace string) error
}

// VectorStores provisions the installation's vector store for namespaces.
type VectorStores struct {
	Client client.Client
	Config *ConfigCache
	Admin  vectorstore.Admin
}

// vectorStoreSchema is the schema (and role) of a namespace.
func vectorStoreSchema(namespace string) string { return vectorstore.SchemaName(namespace) }

// ensureVectorStore asks the provider to ready a namespace's corner of the store.
func ensureVectorStore(ctx context.Context, p VectorStoreProvider, namespace string) error {
	if p == nil {
		return errVectorStoreNotConfigured
	}
	return p.Ensure(ctx, namespace)
}

// Ensure makes the namespace's Secret current: the schema and role exist and the Secret
// holds the role's login. A Secret that already matches the setting costs no call to the
// database, so a reconcile does not reach it; a changed endpoint, a lost Secret or an
// incomplete one provisions again, keeping the password if there is one.
func (v *VectorStores) Ensure(ctx context.Context, namespace string) error {
	settings := v.Config.GetVectorStore()
	if settings == nil {
		return errVectorStoreNotConfigured
	}
	ep, err := vectorstore.ParseEndpoint(settings.Endpoint)
	if err != nil {
		return err
	}
	existing := &corev1.Secret{}
	key := types.NamespacedName{Namespace: namespace, Name: vectorStoreSecretName}
	err = v.Client.Get(ctx, key, existing)
	if err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	found := err == nil
	if found && !existing.DeletionTimestamp.IsZero() {
		return fmt.Errorf("the vector store of namespace %s is being removed; it is made again once that finishes", namespace)
	}
	if found && storeSecretCurrent(existing, ep, settings, namespace) {
		return nil
	}
	return v.provision(ctx, namespace, ep, settings, existing, found)
}

// storeSecretCurrent reports whether the Secret already holds a login for this endpoint
// and this namespace's schema.
func storeSecretCurrent(s *corev1.Secret, ep vectorstore.Endpoint, settings *kubemootv1alpha1.VectorStoreSettings, namespace string) bool {
	return string(s.Data[secretKeyStoreHost]) == ep.Host &&
		string(s.Data[secretKeyStorePort]) == strconv.Itoa(ep.Port) &&
		string(s.Data[secretKeyStoreDatabase]) == ep.Database &&
		string(s.Data[secretKeyStoreSchema]) == vectorStoreSchema(namespace) &&
		string(s.Data[secretKeyStoreSSLMode]) == sslModeOf(settings) &&
		string(s.Data[secretKeyStoreProvision]) == vectorstore.ProvisioningVersion &&
		string(s.Data[secretKeyUsername]) == vectorStoreSchema(namespace) &&
		len(s.Data[secretKeyPassword]) > 0
}

func (v *VectorStores) provision(ctx context.Context, namespace string, ep vectorstore.Endpoint,
	settings *kubemootv1alpha1.VectorStoreSettings, existing *corev1.Secret, found bool) error {
	login, err := v.adminLogin(ctx, ep, settings)
	if err != nil {
		return err
	}
	password := string(existing.Data[secretKeyPassword])
	if password == "" {
		if password, err = generatePassword(); err != nil {
			return err
		}
	}
	tenant := vectorstore.Tenant{
		Schema: vectorStoreSchema(namespace), Role: vectorStoreSchema(namespace), Password: password,
		// No Secret: a schema of this name is left over from an earlier namespace of the name.
		Fresh: !found,
	}
	if err := v.Admin.Ensure(ctx, login, tenant); err != nil {
		vectorStoreProvisions.WithLabelValues(probeError).Inc()
		return fmt.Errorf("provision the vector store for namespace %s: %w", namespace, err)
	}
	vectorStoreProvisions.WithLabelValues(probeOK).Inc()
	desired := storeSecret(namespace, ep, sslModeOf(settings), tenant)
	if !found {
		return v.Client.Create(ctx, desired)
	}
	existing.Data, existing.Labels = desired.Data, desired.Labels
	controllerutil.AddFinalizer(existing, vectorStoreFinalizer)
	return v.Client.Update(ctx, existing)
}

// adminLogin reads the administrator's login from the Secret the setting names.
func (v *VectorStores) adminLogin(ctx context.Context, ep vectorstore.Endpoint, settings *kubemootv1alpha1.VectorStoreSettings) (vectorstore.Login, error) {
	ref := settings.AdminSecretRef
	if ref.Namespace == "" {
		ref.Namespace = operatorNamespace()
	}
	secret := &corev1.Secret{}
	if err := v.Client.Get(ctx, types.NamespacedName{Namespace: ref.Namespace, Name: ref.Name}, secret); err != nil {
		return vectorstore.Login{}, fmt.Errorf("the vector store administrator Secret %s/%s: %w", ref.Namespace, ref.Name, err)
	}
	user, pass := string(secret.Data[secretKeyUsername]), string(secret.Data[secretKeyPassword])
	if user == "" || pass == "" {
		return vectorstore.Login{}, fmt.Errorf("the vector store administrator Secret %s/%s needs the keys %s and %s",
			ref.Namespace, ref.Name, secretKeyUsername, secretKeyPassword)
	}
	return vectorstore.Login{Endpoint: ep, Username: user, Password: pass, SSLMode: sslModeOf(settings)}, nil
}

// storeSecret is the Secret a namespace's pods read the store's login from.
func storeSecret(namespace string, ep vectorstore.Endpoint, sslMode string, t vectorstore.Tenant) *corev1.Secret {
	return &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name: vectorStoreSecretName, Namespace: namespace,
			Labels:     map[string]string{labelManagedBy: managedByValue, labelComponent: componentVectorStore},
			Finalizers: []string{vectorStoreFinalizer},
		},
		Type: corev1.SecretTypeOpaque,
		Data: map[string][]byte{
			secretKeyUsername:       []byte(t.Role),
			secretKeyPassword:       []byte(t.Password),
			secretKeyStoreHost:      []byte(ep.Host),
			secretKeyStorePort:      []byte(strconv.Itoa(ep.Port)),
			secretKeyStoreDatabase:  []byte(ep.Database),
			secretKeyStoreSchema:    []byte(t.Schema),
			secretKeyStoreSSLMode:   []byte(sslMode),
			secretKeyStoreProvision: []byte(vectorstore.ProvisioningVersion),
		},
	}
}

// sslModeOf is the sslmode of the setting, require when it names none.
func sslModeOf(settings *kubemootv1alpha1.VectorStoreSettings) string {
	if settings.SSLMode == "" {
		return vectorstore.DefaultSSLMode
	}
	return settings.SSLMode
}

// generatePassword is a random password for a namespace's role.
func generatePassword() (string, error) {
	b := make([]byte, storePasswordBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// storeEnvNames are the environment variables of one reader of the namespace's Secret, by the
// Secret's keys. Every value comes from the Secret, so a pod holds no address and no password
// of its own.
type storeEnvNames struct{ host, port, database, schema, sslMode, user, password string }

var (
	// indexerStoreEnv is what the indexer reads.
	indexerStoreEnv = storeEnvNames{
		host: envVectorstoreHost, port: envVectorstorePort, database: envVectorstoreDatabase, schema: envVectorstoreSchema,
		sslMode: envVectorstoreSSLMode, user: envVectorstoreUser, password: envVectorstorePassword,
	}
	// pythonStoreEnv is what the Python query service reads, kept for its last release.
	pythonStoreEnv = storeEnvNames{
		host: "KUBEMOOT_DB_HOST", port: "KUBEMOOT_DB_PORT", database: "KUBEMOOT_DB_NAME", schema: "KUBEMOOT_DB_SCHEMA",
		sslMode: "KUBEMOOT_DB_SSLMODE", user: envDBUser, password: "KUBEMOOT_DB_PASSWORD",
	}
)

// storeEnv is the environment of a pod that reads the namespace's Secret.
func storeEnv(n storeEnvNames) []corev1.EnvVar {
	fromSecret := func(name, key string) corev1.EnvVar {
		return corev1.EnvVar{Name: name, ValueFrom: &corev1.EnvVarSource{SecretKeyRef: &corev1.SecretKeySelector{
			LocalObjectReference: corev1.LocalObjectReference{Name: vectorStoreSecretName}, Key: key,
		}}}
	}
	return []corev1.EnvVar{
		fromSecret(n.host, secretKeyStoreHost),
		fromSecret(n.port, secretKeyStorePort),
		fromSecret(n.database, secretKeyStoreDatabase),
		fromSecret(n.schema, secretKeyStoreSchema),
		fromSecret(n.sslMode, secretKeyStoreSSLMode),
		fromSecret(n.user, secretKeyUsername),
		fromSecret(n.password, secretKeyPassword),
	}
}
