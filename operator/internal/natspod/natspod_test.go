package natspod

import (
	"testing"

	corev1 "k8s.io/api/core/v1"

	"github.com/kubemoot/kubemoot/operator/pkg/natsconn"
)

func pod() *corev1.PodSpec {
	return &corev1.PodSpec{
		InitContainers: []corev1.Container{{Name: "kubemoot-sidecar"}},
		Containers:     []corev1.Container{{Name: "agent"}, {Name: "other"}},
	}
}

func envOf(c corev1.Container, name string) *corev1.EnvVar {
	for i := range c.Env {
		if c.Env[i].Name == name {
			return &c.Env[i]
		}
	}
	return nil
}

func TestNothingSetChangesNothing(t *testing.T) {
	spec := pod()
	fromGetenv(func(string) string { return "" }).Apply(spec, "agent", "kubemoot-sidecar")
	if len(spec.Volumes) != 0 || len(spec.Containers[0].Env) != 0 || len(spec.InitContainers[0].Env) != 0 {
		t.Fatalf("an unset source must leave the pod alone: %+v", spec)
	}
}

func TestTLSSettingsAreMountedAndNamed(t *testing.T) {
	env := map[string]string{EnvCASecret: "nats-ca", EnvCAKey: "bundle.pem", EnvClientSecret: "nats-client"}
	spec := pod()
	fromGetenv(func(k string) string { return env[k] }).Apply(spec, "agent", "kubemoot-sidecar")

	if len(spec.Volumes) != 2 {
		t.Fatalf("want 2 volumes, got %d", len(spec.Volumes))
	}
	if items := spec.Volumes[0].Secret.Items; len(items) != 1 || items[0].Key != "bundle.pem" || items[0].Path != "ca.crt" {
		t.Errorf("the CA key must be projected as ca.crt: %+v", items)
	}
	for _, c := range []corev1.Container{spec.Containers[0], spec.InitContainers[0]} {
		wantTLSEnv(t, c)
	}
	if len(spec.Containers[1].Env) != 0 || len(spec.Containers[1].VolumeMounts) != 0 {
		t.Errorf("a container not named gets nothing: %+v", spec.Containers[1])
	}
}

func wantTLSEnv(t *testing.T, c corev1.Container) {
	t.Helper()
	for name, want := range map[string]string{
		natsconn.EnvCAFile:         "/etc/kubemoot/nats-conn/ca/ca.crt",
		natsconn.EnvClientCertFile: "/etc/kubemoot/nats-conn/client/tls.crt",
		natsconn.EnvClientKeyFile:  "/etc/kubemoot/nats-conn/client/tls.key",
	} {
		if e := envOf(c, name); e == nil || e.Value != want {
			t.Errorf("%s: %s = %+v, want %s", c.Name, name, e, want)
		}
	}
}

func TestACredentialIsMountedOnlyIntoTheContainersNamed(t *testing.T) {
	spec := pod()
	Source{}.ApplyCreds(spec, "nats.a.alpha.scout.agent", "_INBOX.alpha.scout.agent", "agent")
	c := spec.Containers[0]
	wantEnv(t, c, natsconn.EnvCredsFile, "/etc/kubemoot/nats-conn/auth/nats.creds")
	wantEnv(t, c, natsconn.EnvInboxPrefix, "_INBOX.alpha.scout.agent")
	if len(c.VolumeMounts) != 1 || !c.VolumeMounts[0].ReadOnly {
		t.Errorf("mounts: %+v", c.VolumeMounts)
	}
	if len(spec.Volumes) != 1 || spec.Volumes[0].Secret.SecretName != "nats.a.alpha.scout.agent" ||
		spec.Volumes[0].Secret.Optional != nil {
		t.Errorf("the Secret must be required, so a pod without a credential does not start: %+v", spec.Volumes)
	}
	for _, other := range []corev1.Container{spec.Containers[1], spec.InitContainers[0]} {
		if len(other.Env) != 0 || len(other.VolumeMounts) != 0 {
			t.Errorf("%s holds the credential of another container: %+v", other.Name, other)
		}
	}
}

func wantEnv(t *testing.T, c corev1.Container, name, want string) {
	t.Helper()
	if e := envOf(c, name); e == nil || e.Value != want {
		t.Errorf("%s = %+v, want %s", name, e, want)
	}
}

func TestApplyTwiceDoesNotDuplicate(t *testing.T) {
	s := fromGetenv(func(k string) string { return map[string]string{EnvCASecret: "ca"}[k] })
	spec := pod()
	s.Apply(spec, "agent")
	s.Apply(spec, "agent")
	if len(spec.Volumes) != 1 || len(spec.Containers[0].Env) != 1 || len(spec.Containers[0].VolumeMounts) != 1 {
		t.Fatalf("applied twice: %+v", spec)
	}
}

func TestSecretNamesAreDistinctAndSkipBlanks(t *testing.T) {
	s := Source{CASecret: sharedName, ClientSecret: sharedName}
	got := s.SecretNames()
	if len(got) != 1 || got[0] != sharedName {
		t.Fatalf("got %v", got)
	}
	if n := (Source{}).SecretNames(); len(n) != 0 {
		t.Fatalf("empty source names %v", n)
	}
}

const sharedName = "shared"
