package controller

import (
	"context"
	"slices"
	"strings"
	"testing"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

const (
	workspacePath = "/kubemoot/workspace"
	toolboxPath   = "/toolbox"
)

func isolatedSandbox() *kubemootv1alpha1.MCPServer {
	mcp := codeSandboxMCPServer(kubemootv1alpha1.TransportHTTP, nil)
	uid := int64(1000)
	mcp.Spec.SecurityMode = kubemootv1alpha1.SecurityModeRelaxed
	mcp.Spec.SecurityContext = &corev1.SecurityContext{RunAsUser: &uid, RunAsGroup: &uid}
	mcp.Spec.IsolatedExecution = &kubemootv1alpha1.IsolatedExecution{}
	mcp.Spec.EmptyDirVolumes = []kubemootv1alpha1.EmptyDirVolume{{MountPath: workspacePath, SizeLimit: "64Mi"}}
	mcp.Spec.SecretVolumes = []kubemootv1alpha1.SecretVolume{{Name: "server-only", MountPath: "/etc/server"}}
	mcp.Spec.SecretRef = "server-env"
	mcp.Spec.ImageVolumes = []kubemootv1alpha1.ImageVolume{{Image: "r/t@sha256:x", MountPath: toolboxPath}}
	mcp.Spec.Sidecars = []corev1.Container{{Name: "workspace-access", Image: "wa:1"}}
	return mcp
}

func sandboxPod(mcp *kubemootv1alpha1.MCPServer) corev1.PodSpec {
	r := &MCPServerReconciler{ConfigCache: NewConfigCache()}
	return r.buildDeployment(mcp).Spec.Template.Spec
}

func mountPaths(c corev1.Container) []string {
	paths := make([]string, 0, len(c.VolumeMounts))
	for _, m := range c.VolumeMounts {
		paths = append(paths, m.MountPath)
	}
	slices.Sort(paths)
	return paths
}

func TestIsolatedExecutionAddsARunnerThatSharesNoVolumeOfTheServers(t *testing.T) {
	spec := sandboxPod(isolatedSandbox())
	if len(spec.Containers) != 2 || spec.Containers[1].Name != runnerContainerName {
		t.Fatalf("want the server and the runner, got %+v", spec.Containers)
	}
	server, run := spec.Containers[0], spec.Containers[1]
	if got := mountPaths(run); !slices.Equal(got, []string{"/artifacts", workspacePath, "/tmp", toolboxPath}) {
		t.Errorf("runner mounts %v", got)
	}
	assertNothingShared(t, run, append([]corev1.Container{server}, spec.InitContainers...))
	if run.Image != server.Image || !slices.Equal(run.Command, []string{runnerProcess}) || len(run.EnvFrom) != 0 {
		t.Errorf("runner: %+v", run)
	}
	if got := literalEnv(run.Env, envScratchDirs); got != "/kubemoot/workspace,/artifacts,/tmp" {
		t.Errorf("scratch dirs %q", got)
	}
	if spec.ShareProcessNamespace != nil {
		t.Error("the containers must keep their own process lists")
	}
	assertChannel(t, server, run)
}

// assertNothingShared fails when the runner mounts a volume another container mounts; images are read-only.
func assertNothingShared(t *testing.T, run corev1.Container, others []corev1.Container) {
	t.Helper()
	shared := map[string]bool{}
	for _, c := range others {
		for _, m := range c.VolumeMounts {
			shared[m.Name] = true
		}
	}
	for _, m := range run.VolumeMounts {
		if shared[m.Name] && !strings.HasPrefix(m.Name, "image-vol-") {
			t.Errorf("the runner mounts %s, a volume of the server's", m.Name)
		}
	}
}

func assertChannel(t *testing.T, server, run corev1.Container) {
	t.Helper()
	for _, c := range []corev1.Container{server, run} {
		if literalEnv(c.Env, envRunnerAddr) != "127.0.0.1:3999" {
			t.Errorf("%s: no runner address: %+v", c.Name, c.Env)
		}
		i := slices.IndexFunc(c.Env, func(e corev1.EnvVar) bool { return e.Name == envRunnerKey })
		if i < 0 || c.Env[i].Value != "" || c.Env[i].ValueFrom.SecretKeyRef.Name != "code-sandbox-runner-key" {
			t.Errorf("%s: the key must come from the Secret", c.Name)
		}
	}
}

func TestTheRunnerIsRestrictedAndSized(t *testing.T) {
	mcp := isolatedSandbox()
	added := []corev1.Capability{"SYS_ADMIN"}
	mcp.Spec.SecurityContext.Capabilities = &corev1.Capabilities{Add: added}
	run := sandboxPod(mcp).Containers[1]
	sc := run.SecurityContext
	assertSandboxContainerContext(t, sc)
	if !boolIs(sc.ReadOnlyRootFilesystem, true) || len(sc.Capabilities.Add) != 0 {
		t.Errorf("runner security context %+v", sc)
	}
	if run.Resources.Limits.Memory().String() != "512Mi" || run.Resources.Requests.Cpu().String() != "100m" {
		t.Errorf("default runner resources follow the server's: %+v", run.Resources)
	}
	mcp.Spec.IsolatedExecution.Resources = &corev1.ResourceRequirements{
		Limits: corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("2Gi")}}
	if got := sandboxPod(mcp).Containers[1].Resources.Limits.Memory().String(); got != "2Gi" {
		t.Errorf("runner resources %s", got)
	}
}

func TestTheTokenIsMountedInTheRunnerAloneAndOnlyWhenAsked(t *testing.T) {
	mcp := isolatedSandbox()
	mcp.Spec.ServiceAccountName = "reader"
	for _, ask := range []bool{false, true} {
		mcp.Spec.IsolatedExecution.ClusterAccess = ask
		spec := sandboxPod(mcp)
		if !boolIs(spec.AutomountServiceAccountToken, false) {
			t.Fatal("the pod must not mount the token by itself")
		}
		if got := slices.Contains(mountPaths(spec.Containers[1]), tokenMountPath); got != ask {
			t.Errorf("asked %t: the runner has the token: %t", ask, got)
		}
		for _, c := range append([]corev1.Container{spec.Containers[0]}, spec.InitContainers...) {
			if slices.Contains(mountPaths(c), tokenMountPath) {
				t.Errorf("%s has the token", c.Name)
			}
		}
	}
}

func TestScratchFollowsTheSandboxSettings(t *testing.T) {
	mcp := isolatedSandbox()
	mcp.Spec.EmptyDirVolumes = append(mcp.Spec.EmptyDirVolumes,
		kubemootv1alpha1.EmptyDirVolume{MountPath: "/kubemoot/more"})
	mcp.Spec.Env = []corev1.EnvVar{{Name: envSandboxTmpDir, Value: "/scratch"}, {Name: envSandboxTmpSize, Value: "1g"}}
	mcp.Spec.Port = runnerChannelPort
	spec := sandboxPod(mcp)
	run := spec.Containers[1]
	if got := literalEnv(run.Env, envScratchDirs); got != "/kubemoot/workspace,/artifacts,/kubemoot/more,/tmp,/scratch" {
		t.Errorf("scratch dirs %q", got)
	}
	if literalEnv(run.Env, envSandboxTmpDir) != "/scratch" || literalEnv(run.Env, envRunnerAddr) != "127.0.0.1:4000" {
		t.Errorf("runner env %+v", run.Env)
	}
	tmp := spec.Volumes[slices.IndexFunc(spec.Volumes, func(v corev1.Volume) bool { return v.Name == "program-scratch-2" })]
	assertOneWorkspaceVolume(t, run)
	if tmp.EmptyDir.Medium != corev1.StorageMediumMemory || tmp.EmptyDir.SizeLimit.String() != "1Gi" {
		t.Errorf("temporary volume %+v", tmp.EmptyDir)
	}
	if tmpSize("lots").String() != defaultRunnerTmpSz {
		t.Error("a size that is not one gets the default")
	}
}

// assertOneWorkspaceVolume holds the two workspace names to one volume, as the server has them.
func assertOneWorkspaceVolume(t *testing.T, run corev1.Container) {
	t.Helper()
	names := map[string]string{}
	for _, m := range run.VolumeMounts {
		names[m.MountPath] = m.Name
	}
	if names[workspacePath] == "" || names[workspacePath] != names["/artifacts"] {
		t.Errorf("want one volume at both workspace paths: %v", names)
	}
}

func TestOtherServersAndConfinementOffKeepOneContainer(t *testing.T) {
	off := isolatedSandbox()
	off.Spec.Env = []corev1.EnvVar{{Name: envConfinement, Value: confinementOff}}
	plain := isolatedSandbox()
	plain.Spec.IsolatedExecution = nil
	for name, mcp := range map[string]*kubemootv1alpha1.MCPServer{"off": off, "none": plain} {
		spec := sandboxPod(mcp)
		if len(spec.Containers) != 1 || literalEnv(spec.Containers[0].Env, envRunnerAddr) != "" {
			t.Errorf("%s: want the server alone, got %+v", name, spec.Containers)
		}
		if len(spec.Volumes) != 3 || spec.AutomountServiceAccountToken == nil {
			t.Errorf("%s: the pod's volumes changed: %+v", name, spec.Volumes)
		}
	}
}

// keyReconciler is a reconciler over an empty fake API server.
func keyReconciler(t *testing.T) *MCPServerReconciler {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := kubemootv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	return &MCPServerReconciler{Client: fake.NewClientBuilder().WithScheme(scheme).Build(), Scheme: scheme}
}

// keysOf makes the keys of mcp and returns their hash and the two Secrets.
func keysOf(t *testing.T, r *MCPServerReconciler, mcp *kubemootv1alpha1.MCPServer) (string, *corev1.Secret, *corev1.Secret) {
	t.Helper()
	hash, err := r.ensureChannelKeys(context.Background(), mcp)
	if err != nil {
		t.Fatal(err)
	}
	get := func(name string) *corev1.Secret {
		s := &corev1.Secret{}
		if err := r.Get(context.Background(), types.NamespacedName{Namespace: mcp.Namespace, Name: name}, s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	return hash, get(runnerKeyName(mcp)), get(callerKeyName(mcp))
}

func TestTheKeysAreMadeOnceOwnedAndDifferent(t *testing.T) {
	r := keyReconciler(t)
	mcp := isolatedSandbox()
	mcp.UID = "uid"
	hash, runner, caller := keysOf(t, r, mcp)
	again, runnerAgain, _ := keysOf(t, r, mcp)
	if hash == "" || hash != again || string(runner.Data[runnerKeyField]) != string(runnerAgain.Data[runnerKeyField]) {
		t.Fatalf("the keys must be made once: %q %q", hash, again)
	}
	if string(runner.Data[runnerKeyField]) == string(caller.Data[secretKeyBearerToken]) {
		t.Error("the two keys must differ")
	}
	for _, s := range []*corev1.Secret{runner, caller} {
		if len(s.OwnerReferences) != 1 || !boolIs(s.Immutable, true) {
			t.Errorf("%s must be owned and immutable: %+v", s.Name, s.ObjectMeta)
		}
	}
	if len(caller.Data[secretKeyBearerToken]) != 2*channelKeyBytes {
		t.Errorf("caller key: %d characters", len(caller.Data[secretKeyBearerToken]))
	}
}

// A key that is deleted is made again, and the hash on the pod template follows, which rolls the pod.
func TestANewKeyRollsThePod(t *testing.T) {
	r := keyReconciler(t)
	mcp := isolatedSandbox()
	mcp.UID = "uid"
	hash, _, caller := keysOf(t, r, mcp)
	if err := r.Delete(context.Background(), caller); err != nil {
		t.Fatal(err)
	}
	changed, _, _ := keysOf(t, r, mcp)
	if changed == hash {
		t.Error("a new key must change the hash")
	}
	r.ConfigCache = NewConfigCache()
	before := r.buildDeployment(mcp)
	after := before.DeepCopy()
	setChannelKeysHash(before, hash)
	setChannelKeysHash(after, changed)
	if computeDeploymentHash(before) == computeDeploymentHash(after) {
		t.Error("a new key must roll the pod")
	}
}

func TestAKeySecretOfSomeoneElseIsRefused(t *testing.T) {
	r := keyReconciler(t)
	mcp := isolatedSandbox()
	mcp.UID = "uid"
	foreign := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: callerKeyName(mcp), Namespace: mcp.Namespace},
		Data: map[string][]byte{secretKeyBearerToken: []byte("not-ours")}}
	if err := r.Create(context.Background(), foreign); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ensureChannelKeys(context.Background(), mcp); err == nil {
		t.Fatal("want the foreign Secret refused")
	}
}

func TestAServerWithOneContainerGetsNoKeys(t *testing.T) {
	r := keyReconciler(t)
	mcp := isolatedSandbox()
	mcp.Spec.IsolatedExecution = nil
	if hash, err := r.ensureChannelKeys(context.Background(), mcp); hash != "" || err != nil {
		t.Fatalf("got %q %v", hash, err)
	}
	secrets := &corev1.SecretList{}
	if err := r.List(context.Background(), secrets); err != nil || len(secrets.Items) != 0 {
		t.Fatalf("no Secret is made: %v %v", secrets.Items, err)
	}
}

// What the gateway and the tool indexer present to the server is its caller key, and only the server
// holds it in the pod.
func TestCallersPresentTheCallerKey(t *testing.T) {
	r := keyReconciler(t)
	mcp := isolatedSandbox()
	mcp.UID = "uid"
	_, _, caller := keysOf(t, r, mcp)
	cred, err := resolveRegistryCredential(context.Background(), r.Client, mcp)
	if err != nil {
		t.Fatal(err)
	}
	if cred.Header != headerAuthorization || cred.Value != bearerPrefix+string(caller.Data[secretKeyBearerToken]) {
		t.Errorf("the gateway's header: %s", cred.Header)
	}
	index := buildMCPServerToolIndexRAGSource(mcp, "embedder")
	if got := index.Spec.Source.MCPServer.AuthSecretRef; got != caller.Name {
		t.Errorf("the indexer reads %q, want %q", got, caller.Name)
	}
	spec := sandboxPod(mcp)
	holds := func(c corev1.Container) bool {
		return slices.ContainsFunc(c.Env, func(e corev1.EnvVar) bool {
			return e.ValueFrom != nil && e.ValueFrom.SecretKeyRef != nil && e.ValueFrom.SecretKeyRef.Name == caller.Name
		})
	}
	if !holds(spec.Containers[0]) || holds(spec.Containers[1]) {
		t.Error("the caller key is the server container's alone")
	}
}
