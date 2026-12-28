package controller

import corev1 "k8s.io/api/core/v1"

func applyIsolatedExecution(mcpServer *MCPServer, spec *corev1.PodSpec) {
	server := &spec.Containers[0]
	volumes, mounts := runnerScratch(mcpServer)
	runner := corev1.Container{
		Name:         "program-runner",
		Image:        server.Image,
		VolumeMounts: mounts,
		SecurityContext: &corev1.SecurityContext{
			AllowPrivilegeEscalation: boolPtr(false),
			Capabilities:             &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
			SeccompProfile:           &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
		},
	}
	// Never server.VolumeMounts, EnvFrom, SeccompProfileTypeUnconfined, Privileged: boolPtr(true) or ShareProcessNamespace.
	spec.Volumes = append(spec.Volumes, volumes...)
	spec.Containers = append(spec.Containers, runner)
}

func runnerScratch(mcpServer *MCPServer) ([]corev1.Volume, []corev1.VolumeMount) {
	var volumes []corev1.Volume
	var mounts []corev1.VolumeMount
	for _, ev := range mcpServer.Spec.EmptyDirVolumes {
		volumes = append(volumes, corev1.Volume{Name: "program-scratch", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}})
		mounts = append(mounts, corev1.VolumeMount{Name: "program-scratch", MountPath: ev.MountPath})
	}
	return volumes, mounts
}
