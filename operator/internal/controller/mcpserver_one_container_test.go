package controller

import (
	"encoding/json"
	"os"
	"testing"

	corev1 "k8s.io/api/core/v1"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// unchangedServer uses most of what a server with one container can ask for.
func unchangedServer() *kubemootv1alpha1.MCPServer {
	mcp := codeSandboxMCPServer(kubemootv1alpha1.TransportHTTP, nil)
	uid := int64(1000)
	mcp.Spec.SecurityContext = &corev1.SecurityContext{RunAsUser: &uid, RunAsGroup: &uid}
	mcp.Spec.EmptyDirVolumes = []kubemootv1alpha1.EmptyDirVolume{{MountPath: "/kubemoot/workspace", SizeLimit: "64Mi"}}
	mcp.Spec.SecretVolumes = []kubemootv1alpha1.SecretVolume{{Name: "server-only", MountPath: "/etc/server"}}
	mcp.Spec.SecretRef = "server-env"
	mcp.Spec.ServiceAccountName = "reader"
	mcp.Spec.Sidecars = []corev1.Container{{Name: "workspace-access", Image: "wa:1"}}
	return mcp
}

// A server without isolatedExecution keeps the pod template it had before the field existed: the file is
// that template.
func TestAServerWithOneContainerRendersAsBefore(t *testing.T) {
	want, err := os.ReadFile("testdata/mcpserver-one-container-pod.json")
	if err != nil {
		t.Fatal(err)
	}
	r := &MCPServerReconciler{ConfigCache: NewConfigCache()}
	got, err := json.MarshalIndent(r.buildDeployment(unchangedServer()).Spec.Template, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if string(got)+"\n" != string(want) {
		t.Errorf("the pod template changed:\n%s", got)
	}
}
