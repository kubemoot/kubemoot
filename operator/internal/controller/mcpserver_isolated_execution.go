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
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"path"
	"slices"
	"strings"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
)

// An MCPServer with spec.isolatedExecution gets a second container that runs the code the server
// executes. The image's contract: its "runner" process serves the server over the pod's loopback, and
// the settings below tell each side of the channel.
const (
	runnerContainerName = "program-runner"
	runnerProcess       = "/cnb/process/runner"
	runnerChannelPort   = 3999

	envRunnerAddr     = "SANDBOX_RUNNER_ADDR"
	envRunnerKey      = "SANDBOX_RUNNER_KEY"
	envScratchDirs    = "SANDBOX_SCRATCH_DIRS"
	envSandboxTmpDir  = "SANDBOX_TMPDIR"
	envSandboxTmpSize = "SANDBOX_TMP_SIZE"
	envConfinement    = "SANDBOX_CONFINEMENT"
	confinementOff    = "off"

	runnerKeySuffix    = "-runner-key"
	runnerKeyField     = "key"
	runnerKeyBytes     = 32
	defaultRunnerTmp   = "/tmp"
	defaultRunnerTmpSz = "256Mi"
	// kubemootMountRoot holds the paths Kubemoot itself mounts at; nothing of an image lives there.
	kubemootMountRoot = "/kubemoot"

	tokenVolumeName   = "program-token"
	tokenMountPath    = "/var/run/secrets/kubernetes.io/serviceaccount"
	tokenLifetimeSecs = int64(3607)
	rootCAConfigMap   = "kube-root-ca.crt"
	rootCAFile        = "ca.crt"
	// The files of the token volume, named as Kubernetes names them when it mounts the token.
	programTokenFile     = "token"
	programNamespaceFile = "namespace"
)

// isolatesExecution reports whether the pod gets the second container. SANDBOX_CONFINEMENT=off asks for
// programs that run in the server's container with no isolation, so it wins.
func isolatesExecution(mcpServer *kubemootv1alpha1.MCPServer) bool {
	return mcpServer.Spec.IsolatedExecution != nil && literalEnv(mcpServer.Spec.Env, envConfinement) != confinementOff
}

// literalEnv is the literal value of the variable name, or empty.
func literalEnv(env []corev1.EnvVar, name string) string {
	for _, e := range env {
		if e.Name == name {
			return e.Value
		}
	}
	return ""
}

func runnerKeyName(mcpServer *kubemootv1alpha1.MCPServer) string {
	return boundedName(mcpServer.Name + runnerKeySuffix)
}

// ensureRunnerKey makes the Secret holding the key the server proves itself to the runner with. A Secret
// and not a literal value: code that may read pods must not learn it from the pod's spec.
func (r *MCPServerReconciler) ensureRunnerKey(ctx context.Context, mcpServer *kubemootv1alpha1.MCPServer) error {
	if !isolatesExecution(mcpServer) {
		return nil
	}
	name := types.NamespacedName{Namespace: mcpServer.Namespace, Name: runnerKeyName(mcpServer)}
	err := r.Get(ctx, name, &corev1.Secret{})
	if !apierrors.IsNotFound(err) {
		return err
	}
	random := make([]byte, runnerKeyBytes)
	if _, err := rand.Read(random); err != nil {
		return fmt.Errorf("make the runner key: %w", err)
	}
	immutable := true
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: name.Name, Namespace: name.Namespace,
			Labels: mcpServerPodLabels(mcpServer)},
		Immutable: &immutable,
		Data:      map[string][]byte{runnerKeyField: []byte(hex.EncodeToString(random))},
	}
	if err := controllerutil.SetControllerReference(mcpServer, secret, r.Scheme); err != nil {
		return err
	}
	if err := r.Create(ctx, secret); err != nil && !apierrors.IsAlreadyExists(err) {
		return fmt.Errorf("create the runner key Secret %s: %w", name.Name, err)
	}
	return nil
}

// applyIsolatedExecution adds the runner container to the pod. The server's container is the first and
// stays as it is but for the channel's settings.
func applyIsolatedExecution(mcpServer *kubemootv1alpha1.MCPServer, spec *corev1.PodSpec) {
	if !isolatesExecution(mcpServer) {
		return
	}
	server := &spec.Containers[0]
	addr := corev1.EnvVar{Name: envRunnerAddr, Value: fmt.Sprintf("127.0.0.1:%d", runnerPort(mcpServer))}
	key := corev1.EnvVar{Name: envRunnerKey, ValueFrom: &corev1.EnvVarSource{SecretKeyRef: &corev1.SecretKeySelector{
		LocalObjectReference: corev1.LocalObjectReference{Name: runnerKeyName(mcpServer)}, Key: runnerKeyField,
	}}}
	server.Env = append(slices.Clone(server.Env), addr, key)

	volumes, mounts, scratch := runnerScratch(mcpServer)
	runner := corev1.Container{
		Name:            runnerContainerName,
		Image:           server.Image,
		ImagePullPolicy: server.ImagePullPolicy,
		Command:         []string{runnerProcess},
		Env:             []corev1.EnvVar{addr, key, {Name: envScratchDirs, Value: strings.Join(scratch, ",")}},
		Resources:       runnerResources(mcpServer, server),
		SecurityContext: runnerSecurityContext(server.SecurityContext),
		VolumeMounts:    mounts,
	}
	if dir := literalEnv(mcpServer.Spec.Env, envSandboxTmpDir); dir != "" {
		runner.Env = append(runner.Env, corev1.EnvVar{Name: envSandboxTmpDir, Value: dir})
	}
	_, images := imageVolumesOf(mcpServer)
	runner.VolumeMounts = append(runner.VolumeMounts, images...)
	// No container gets the token by default; the runner alone, when asked.
	spec.AutomountServiceAccountToken = boolPtr(false)
	if mcpServer.Spec.IsolatedExecution.ClusterAccess {
		volume, mount := programToken()
		volumes = append(volumes, volume)
		runner.VolumeMounts = append(runner.VolumeMounts, mount)
	}
	spec.Volumes = append(spec.Volumes, volumes...)
	spec.Containers = append(spec.Containers, runner)
}

// runnerPort is the loopback port of the channel, one the server does not listen on.
func runnerPort(mcpServer *kubemootv1alpha1.MCPServer) int32 {
	if mcpServer.Spec.Port == runnerChannelPort {
		return runnerChannelPort + 1
	}
	return runnerChannelPort
}

// scratchPath is where the runner's own volume for the server's emptyDir path is mounted. Below
// Kubemoot's mount root it is the root, so the runner makes the directory itself and can make it
// read-only for a program; elsewhere it is the path.
func scratchPath(mountPath string) string {
	if path.Dir(path.Clean(mountPath)) == kubemootMountRoot {
		return kubemootMountRoot
	}
	return path.Clean(mountPath)
}

// runnerScratch are the runner's own volumes: one for each path the server has an emptyDir at, and the
// temporary directories. None is a volume of the server's.
func runnerScratch(mcpServer *kubemootv1alpha1.MCPServer) ([]corev1.Volume, []corev1.VolumeMount, []string) {
	var volumes []corev1.Volume
	var mounts []corev1.VolumeMount
	var paths []string
	add := func(dir string, source corev1.EmptyDirVolumeSource) {
		if slices.Contains(paths, dir) {
			return
		}
		name := fmt.Sprintf("program-scratch-%d", len(paths))
		paths = append(paths, dir)
		volumes = append(volumes, corev1.Volume{Name: name, VolumeSource: corev1.VolumeSource{EmptyDir: &source}})
		mounts = append(mounts, corev1.VolumeMount{Name: name, MountPath: dir})
	}
	for _, ev := range mcpServer.Spec.EmptyDirVolumes {
		add(scratchPath(ev.MountPath), corev1.EmptyDirVolumeSource{SizeLimit: quantityPtr(ev.SizeLimit)})
	}
	temp := corev1.EmptyDirVolumeSource{Medium: corev1.StorageMediumMemory,
		SizeLimit: tmpSize(literalEnv(mcpServer.Spec.Env, envSandboxTmpSize))}
	add(defaultRunnerTmp, temp)
	if dir := literalEnv(mcpServer.Spec.Env, envSandboxTmpDir); dir != "" {
		add(path.Clean(dir), temp)
	}
	return volumes, mounts, paths
}

func quantityPtr(value string) *resource.Quantity {
	if value == "" {
		return nil
	}
	q := resource.MustParse(value)
	return &q
}

// tmpSize is the size of the in-memory temporary directory: SANDBOX_TMP_SIZE, a number with an optional
// k, m or g in powers of 1024, or the default. A value the server would refuse gets the default.
func tmpSize(value string) *resource.Quantity {
	units := map[string]string{"k": "Ki", "m": "Mi", "g": "Gi"}
	if n := len(value); n > 0 {
		if unit, ok := units[strings.ToLower(value[n-1:])]; ok {
			value = value[:n-1] + unit
		}
	}
	q, err := resource.ParseQuantity(value)
	if err != nil {
		q = resource.MustParse(defaultRunnerTmpSz)
	}
	return &q
}

func runnerResources(mcpServer *kubemootv1alpha1.MCPServer, server *corev1.Container) corev1.ResourceRequirements {
	if r := mcpServer.Spec.IsolatedExecution.Resources; r != nil {
		return *r.DeepCopy()
	}
	return *server.Resources.DeepCopy()
}

// runnerSecurityContext is the restricted level whatever the server's container asks for, as the same
// user, with a read-only image so that the scratch volumes are all a program can leave anything in.
func runnerSecurityContext(server *corev1.SecurityContext) *corev1.SecurityContext {
	sc := &corev1.SecurityContext{
		RunAsNonRoot:             boolPtr(true),
		AllowPrivilegeEscalation: boolPtr(false),
		ReadOnlyRootFilesystem:   boolPtr(true),
		Capabilities:             &corev1.Capabilities{Drop: []corev1.Capability{dropAllCapability}},
		SeccompProfile:           &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
	}
	if server != nil {
		sc.RunAsUser, sc.RunAsGroup = server.RunAsUser, server.RunAsGroup
	}
	return sc
}

// programToken is the ServiceAccount's credential as Kubernetes mounts it, for one container.
func programToken() (corev1.Volume, corev1.VolumeMount) {
	lifetime := tokenLifetimeSecs
	volume := corev1.Volume{Name: tokenVolumeName, VolumeSource: corev1.VolumeSource{
		Projected: &corev1.ProjectedVolumeSource{Sources: []corev1.VolumeProjection{
			{ServiceAccountToken: &corev1.ServiceAccountTokenProjection{Path: programTokenFile, ExpirationSeconds: &lifetime}},
			{ConfigMap: &corev1.ConfigMapProjection{
				LocalObjectReference: corev1.LocalObjectReference{Name: rootCAConfigMap},
				Items:                []corev1.KeyToPath{{Key: rootCAFile, Path: rootCAFile}},
			}},
			{DownwardAPI: &corev1.DownwardAPIProjection{Items: []corev1.DownwardAPIVolumeFile{{
				Path: programNamespaceFile, FieldRef: &corev1.ObjectFieldSelector{FieldPath: "metadata.namespace"},
			}}}},
		}},
	}}
	return volume, corev1.VolumeMount{Name: tokenVolumeName, MountPath: tokenMountPath, ReadOnly: true}
}
