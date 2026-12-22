package controller

import (
	"slices"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

const (
	toolboxImage   = "registry.example/toolbox@sha256:1111111111111111111111111111111111111111111111111111111111111111"
	toolboxUpdated = "registry.example/toolbox@sha256:2222222222222222222222222222222222222222222222222222222222222222"
	toolboxMount   = "/toolbox"
	extraMount     = "/extra"
)

func imageServer(images ...kubemootv1alpha1.ImageVolume) *kubemootv1alpha1.MCPServer {
	return &kubemootv1alpha1.MCPServer{
		ObjectMeta: metav1.ObjectMeta{Name: "sandbox", Namespace: "crew"},
		Spec: kubemootv1alpha1.MCPServerSpec{
			Transport:       kubemootv1alpha1.TransportStdio,
			Image:           "registry.example/sandbox:1",
			SecretVolumes:   []kubemootv1alpha1.SecretVolume{{Name: "cfg", MountPath: "/cfg"}},
			EmptyDirVolumes: []kubemootv1alpha1.EmptyDirVolume{{MountPath: "/scratch"}},
			Sidecars:        []corev1.Container{{Name: "materializer", Image: "registry.example/side:1"}},
			ImageVolumes:    images,
		},
	}
}

func podOf(s *kubemootv1alpha1.MCPServer) corev1.PodSpec {
	r := &MCPServerReconciler{ConfigCache: NewConfigCache()}
	return r.buildDeployment(s).Spec.Template.Spec
}

func imageVolumesIn(spec corev1.PodSpec) []corev1.Volume {
	var out []corev1.Volume
	for _, v := range spec.Volumes {
		if v.Image != nil {
			out = append(out, v)
		}
	}
	return out
}

func mountAt(c corev1.Container, path string) (corev1.VolumeMount, bool) {
	i := slices.IndexFunc(c.VolumeMounts, func(m corev1.VolumeMount) bool { return m.MountPath == path })
	if i < 0 {
		return corev1.VolumeMount{}, false
	}
	return c.VolumeMounts[i], true
}

// checkImageMount checks one image volume and its mounts: read-only on the main container, on no sidecar.
func checkImageMount(t *testing.T, spec corev1.PodSpec, v corev1.Volume, image, path string) {
	t.Helper()
	if v.Image.Reference != image || v.Image.PullPolicy != corev1.PullIfNotPresent {
		t.Errorf("volume %s = %+v", v.Name, v.Image)
	}
	m, ok := mountAt(spec.Containers[0], path)
	if !ok || !m.ReadOnly || m.Name != v.Name {
		t.Errorf("main container mount at %s = %+v, %v", path, m, ok)
	}
	for _, side := range spec.InitContainers {
		if _, ok := mountAt(side, path); ok {
			t.Errorf("sidecar %s mounts %s", side.Name, path)
		}
	}
}

func TestImageVolumesMountReadOnlyOnTheMainContainerOnly(t *testing.T) {
	spec := podOf(imageServer(
		kubemootv1alpha1.ImageVolume{Image: toolboxImage, MountPath: toolboxMount},
		kubemootv1alpha1.ImageVolume{Image: toolboxUpdated, MountPath: extraMount},
	))
	volumes := imageVolumesIn(spec)
	if len(volumes) != 2 {
		t.Fatalf("want two image volumes, got %+v", spec.Volumes)
	}
	checkImageMount(t, spec, volumes[0], toolboxImage, toolboxMount)
	checkImageMount(t, spec, volumes[1], toolboxUpdated, extraMount)
	if len(spec.InitContainers) != 2 {
		t.Errorf("want the bridge and the declared sidecar only, got %d init containers", len(spec.InitContainers))
	}
}

func TestNoImageVolumeLeavesTheDeploymentUnchanged(t *testing.T) {
	r := &MCPServerReconciler{ConfigCache: NewConfigCache()}
	absent := r.buildDeployment(imageServer())
	empty := r.buildDeployment(imageServer([]kubemootv1alpha1.ImageVolume{}...))
	if computeDeploymentHash(absent) != computeDeploymentHash(empty) {
		t.Error("an empty list renders a different pod than no list")
	}
	if got := imageVolumesIn(absent.Spec.Template.Spec); len(got) != 0 {
		t.Errorf("image volumes without an entry: %+v", got)
	}
	names := make([]string, 0, len(absent.Spec.Template.Spec.Volumes))
	for _, v := range absent.Spec.Template.Spec.Volumes {
		names = append(names, v.Name)
	}
	if want := []string{"secret-vol-0", "empty-vol-0", "mcp-pipes"}; !slices.Equal(names, want) {
		t.Errorf("volumes = %v, want %v", names, want)
	}
}

func TestChangingTheDigestRollsTheDeployment(t *testing.T) {
	r := &MCPServerReconciler{ConfigCache: NewConfigCache()}
	before := r.buildDeployment(imageServer(kubemootv1alpha1.ImageVolume{Image: toolboxImage, MountPath: toolboxMount}))
	after := r.buildDeployment(imageServer(kubemootv1alpha1.ImageVolume{Image: toolboxUpdated, MountPath: toolboxMount}))
	if computeDeploymentHash(before) == computeDeploymentHash(after) {
		t.Error("a new digest kept the deployment hash")
	}
}
