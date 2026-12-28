package controller

import corev1 "k8s.io/api/core/v1"

func buildDeployment(mcpServer *MCPServer) corev1.PodSpec {
	container := corev1.Container{Name: "mcp-server", SecurityContext: &corev1.SecurityContext{
		AllowPrivilegeEscalation: boolPtr(false),
		SeccompProfile:           &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
	}}
	volumes, volumeMounts := buildMCPServerVolumes(mcpServer)
	container.VolumeMounts = volumeMounts
	spec := corev1.PodSpec{Containers: []corev1.Container{container}, Volumes: volumes}
	applyIsolatedExecution(mcpServer, &spec)
	return spec
}
