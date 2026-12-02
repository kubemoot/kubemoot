// Package natspod gives the pods the operator creates their NATS connection: the TLS options the
// installer set once on the chart (a CA bundle and a client certificate), and the credential of the
// workload's own user, each from a Secret, mounted at fixed paths and named to the container by the
// variables in pkg/natsconn. A credential belongs to one component of one crew and is mounted only
// into the containers that name it.
package natspod

import (
	"os"
	"slices"

	corev1 "k8s.io/api/core/v1"

	"github.com/kubemoot/kubemoot/operator/pkg/natsconn"
)

// The chart sets these on the operator; they name the Secrets and the keys in them.
const (
	EnvCASecret     = "KUBEMOOT_NATS_CA_SECRET"
	EnvCAKey        = "KUBEMOOT_NATS_CA_KEY"
	EnvClientSecret = "KUBEMOOT_NATS_CLIENT_SECRET"
	defaultCAKey    = "ca.crt"
	clientCertKey   = "tls.crt"
	clientKeyKey    = "tls.key"
	mountRoot       = "/etc/kubemoot/nats-conn"
	volumeCA        = "nats-conn-ca"
	volumeClient    = "nats-conn-client"
	volumeAuth      = "nats-conn-auth"
	credsFileName   = "nats.creds"
	dirCA           = mountRoot + "/ca"
	dirClient       = mountRoot + "/client"
	dirAuth         = mountRoot + "/auth"
	// CredsKey is the key of a credential Secret that holds the .creds file.
	CredsKey = "nats.creds"
)

// Source is where the connection options come from.
type Source struct {
	CASecret, CAKey string
	ClientSecret    string
}

// FromEnv reads the source from the operator's environment.
func FromEnv() Source { return fromGetenv(os.Getenv) }

func fromGetenv(get func(string) string) Source {
	s := Source{
		CASecret: get(EnvCASecret), CAKey: get(EnvCAKey), ClientSecret: get(EnvClientSecret),
	}
	if s.CAKey == "" {
		s.CAKey = defaultCAKey
	}
	return s
}

// SecretNames lists the Secrets the pods mount, so the operator can copy them into the
// namespaces its workloads run in.
func (s Source) SecretNames() []string {
	var out []string
	for _, n := range []string{s.CASecret, s.ClientSecret} {
		if n != "" && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out
}

// Apply adds the volumes to the pod and the mounts and variables to each container named
// (init containers included). A container the pod does not have is skipped.
func (s Source) Apply(spec *corev1.PodSpec, containers ...string) {
	volumes := s.volumes()
	if len(volumes) == 0 && !s.hasEnv() {
		return
	}
	spec.Volumes = appendMissingVolumes(spec.Volumes, volumes)
	mounts, env := s.mounts(), s.env()
	for _, list := range []*[]corev1.Container{&spec.InitContainers, &spec.Containers} {
		for i := range *list {
			if slices.Contains(containers, (*list)[i].Name) {
				c := &(*list)[i]
				c.VolumeMounts = appendMissingMounts(c.VolumeMounts, mounts)
				c.Env = appendMissingEnv(c.Env, env)
			}
		}
	}
}

func (s Source) hasEnv() bool { return len(s.env()) > 0 }

// fileMount is one Secret mounted as files, and the variables that name them.
type fileMount struct {
	volume, secret, dir string
	items               map[string]string // key to file name; nil mounts every key
	env                 [][2]string       // variable and the file it names
}

// fileMounts is the one list volumes, mounts and variables are all built from.
func (s Source) fileMounts() []fileMount {
	var out []fileMount
	if s.CASecret != "" {
		out = append(out, fileMount{volume: volumeCA, secret: s.CASecret, dir: dirCA,
			items: map[string]string{s.CAKey: defaultCAKey},
			env:   [][2]string{{natsconn.EnvCAFile, dirCA + "/" + defaultCAKey}}})
	}
	if s.ClientSecret != "" {
		out = append(out, fileMount{volume: volumeClient, secret: s.ClientSecret, dir: dirClient,
			env: [][2]string{{natsconn.EnvClientCertFile, dirClient + "/" + clientCertKey},
				{natsconn.EnvClientKeyFile, dirClient + "/" + clientKeyKey}}})
	}
	return out
}

func (s Source) volumes() []corev1.Volume {
	files := s.fileMounts()
	out := make([]corev1.Volume, 0, len(files))
	for _, m := range files {
		out = append(out, secretVolume(m.volume, m.secret, m.items))
	}
	return out
}

func (s Source) mounts() []corev1.VolumeMount {
	files := s.fileMounts()
	out := make([]corev1.VolumeMount, 0, len(files))
	for _, m := range files {
		out = append(out, corev1.VolumeMount{Name: m.volume, MountPath: m.dir, ReadOnly: true})
	}
	return out
}

func (s Source) env() []corev1.EnvVar {
	var out []corev1.EnvVar
	for _, m := range s.fileMounts() {
		for _, e := range m.env {
			out = append(out, corev1.EnvVar{Name: e[0], Value: e[1]})
		}
	}
	return out
}

// secretVolume projects the named keys (source key to file name), or the whole Secret when
// none are given. The Secret must exist: a pod told to use TLS must not start without it.
func secretVolume(name, secret string, items map[string]string) corev1.Volume {
	src := &corev1.SecretVolumeSource{SecretName: secret}
	for key, path := range items {
		src.Items = append(src.Items, corev1.KeyToPath{Key: key, Path: path})
	}
	return corev1.Volume{Name: name, VolumeSource: corev1.VolumeSource{Secret: src}}
}

func appendMissingVolumes(have, add []corev1.Volume) []corev1.Volume {
	for _, v := range add {
		if !slices.ContainsFunc(have, func(h corev1.Volume) bool { return h.Name == v.Name }) {
			have = append(have, v)
		}
	}
	return have
}

func appendMissingMounts(have, add []corev1.VolumeMount) []corev1.VolumeMount {
	for _, m := range add {
		if !slices.ContainsFunc(have, func(h corev1.VolumeMount) bool { return h.Name == m.Name }) {
			have = append(have, m)
		}
	}
	return have
}

func appendMissingEnv(have, add []corev1.EnvVar) []corev1.EnvVar {
	for _, e := range add {
		if !slices.ContainsFunc(have, func(h corev1.EnvVar) bool { return h.Name == e.Name }) {
			have = append(have, e)
		}
	}
	return have
}

// ApplyCreds gives the named containers the credential of their own user: the Secret mounted
// read-only, the variable that names the file, and the inbox prefix the user may subscribe to. It also
// applies the install's TLS settings.
func (s Source) ApplyCreds(spec *corev1.PodSpec, secretName, inboxPrefix string, containers ...string) {
	s.Apply(spec, containers...)
	vol := secretVolume(volumeAuth, secretName, map[string]string{CredsKey: credsFileName})
	spec.Volumes = appendMissingVolumes(spec.Volumes, []corev1.Volume{vol})
	mounts := []corev1.VolumeMount{{Name: volumeAuth, MountPath: dirAuth, ReadOnly: true}}
	env := []corev1.EnvVar{
		{Name: natsconn.EnvCredsFile, Value: dirAuth + "/" + credsFileName},
		{Name: natsconn.EnvInboxPrefix, Value: inboxPrefix},
	}
	for _, list := range []*[]corev1.Container{&spec.InitContainers, &spec.Containers} {
		for i := range *list {
			if slices.Contains(containers, (*list)[i].Name) {
				c := &(*list)[i]
				c.VolumeMounts = appendMissingMounts(c.VolumeMounts, mounts)
				c.Env = appendMissingEnv(c.Env, env)
			}
		}
	}
}
