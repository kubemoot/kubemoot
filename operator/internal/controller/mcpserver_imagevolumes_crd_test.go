package controller

import (
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// The MCPServer CRD in envtest: spec.imageVolumes takes images pinned by digest, at absolute paths.
var _ = Describe("MCPServer imageVolumes", func() {
	hex64 := strings.Repeat("a1", 32)
	pinned := "registry.example:5000/toolbox@sha256:" + hex64
	var counter int
	create := func(volumes ...kubemootv1alpha1.ImageVolume) (*kubemootv1alpha1.MCPServer, error) {
		counter++
		s := &kubemootv1alpha1.MCPServer{ObjectMeta: metav1.ObjectMeta{
			Name: "imgvol-" + time.Now().Format("150405") + "-" + string(rune('a'+counter%26)), Namespace: "default"}}
		s.Spec.Transport = "http"
		s.Spec.Image = "registry.example/sandbox:1"
		s.Spec.ImageVolumes = volumes
		err := k8sClient.Create(ctx, s)
		if err == nil {
			DeferCleanup(func() { _ = k8sClient.Delete(ctx, s) })
		}
		return s, err
	}
	at := func(image, path string) kubemootv1alpha1.ImageVolume {
		return kubemootv1alpha1.ImageVolume{Image: image, MountPath: path}
	}

	DescribeTable("image references",
		func(image string, accepted bool) {
			_, err := create(at(image, toolboxMount))
			Expect(err == nil).To(Equal(accepted), "%v", err)
		},
		Entry("a digest", pinned, true),
		Entry("a tag and a digest", "registry.example/toolbox:1.2@sha256:"+hex64, true),
		Entry("a tag alone", "registry.example/toolbox:1.2", false),
		Entry("no tag or digest", "registry.example/toolbox", false),
		Entry("an uppercase digest", "registry.example/toolbox@sha256:"+strings.ToUpper(hex64), false),
		Entry("a short digest", "registry.example/toolbox@sha256:"+hex64[:63], false),
		Entry("a long digest", pinned+"0", false),
		Entry("no repository", "@sha256:"+hex64, false),
		Entry("empty", "", false),
	)

	DescribeTable("mount paths",
		func(path string, accepted bool) {
			_, err := create(at(pinned, path))
			Expect(err == nil).To(Equal(accepted), "%v", err)
		},
		Entry("a directory", toolboxMount, true),
		Entry("a nested directory", "/workspace/toolbox", true),
		Entry("a name that begins with dots", "/opt/..tools", true),
		Entry("the root", "/", false),
		Entry("the root written twice", "//", false),
		Entry("the root written with a dot", "/.", false),
		Entry("a relative path", "toolbox", false),
		Entry("a parent component", "/toolbox/..", false),
		Entry("a parent component inside", "/a/../b", false),
		Entry("empty", "", false),
	)

	It("refuses two entries at one mount path", func() {
		_, err := create(at(pinned, toolboxMount), at(pinned, toolboxMount))
		Expect(err).To(MatchError(ContainSubstring("Duplicate value")))
	})

	It("takes two entries, and the API server accepts the Deployment built from them", func() {
		s, err := create(at(pinned, toolboxMount), at(pinned, "/extra"))
		Expect(err).NotTo(HaveOccurred())
		r := &MCPServerReconciler{ConfigCache: NewConfigCache()}
		d := r.buildDeployment(s)
		Expect(k8sClient.Create(ctx, d)).To(Succeed())
		DeferCleanup(func() { _ = k8sClient.Delete(ctx, d) })
		Expect(d.Spec.Template.Spec.Volumes).To(HaveLen(2))
		Expect(d.Spec.Template.Spec.Volumes[0].Image).NotTo(BeNil())
	})
})
