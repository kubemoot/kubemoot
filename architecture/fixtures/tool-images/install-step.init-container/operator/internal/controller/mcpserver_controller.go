package controller

import corev1 "k8s.io/api/core/v1"

// imageVolumesOf is one image volume and one read-only mount per ImageVolume.
func imageVolumesOf(images []ImageVolume) ([]corev1.Volume, []corev1.VolumeMount) {
	var volumes []corev1.Volume
	var mounts []corev1.VolumeMount
	for i, iv := range images {
		name := volumeName(i)
		volumes = append(volumes, corev1.Volume{Name: name, VolumeSource: corev1.VolumeSource{
			Image: &corev1.ImageVolumeSource{Reference: iv.Image, PullPolicy: corev1.PullIfNotPresent},
		}})
		mounts = append(mounts, corev1.VolumeMount{Name: name, MountPath: iv.MountPath, ReadOnly: true})
	}
	return volumes, mounts
}

func toolsInstaller() corev1.Container {
	return corev1.Container{Name: "install", Command: []string{"sh", "-c", "apk add yq"}}
}

func bridgeContainer(image string) corev1.Container {
	return corev1.Container{Name: "mcp-bridge", Image: image, Args: []string{"--port", "3001"}}
}
