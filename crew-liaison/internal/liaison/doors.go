package liaison

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Doors says where a namespace's door is. Every namespace with a crew has a Moot (cluster scoped, found
// by the namespace its status names), which has one door, and the Moot's status holds its address.
type Doors interface {
	// Address is the door address the Moot of namespace publishes in status.doorAddress. A Moot
	// that is being deleted still serves its crews. An error means the namespace has no Moot yet
	// (ErrNoMoot), it could not be read, or its door has no address yet (ErrDoorStarting): the
	// door is unavailable, and a question is never sent anywhere else.
	Address(ctx context.Context, namespace string) (string, error)
	// Moots is the door address of every live Moot, by namespace, read once.
	Moots(ctx context.Context) (map[string]string, error)
	// Name is the name of the Moot that owns the namespace, which a crew listing shows. The error is
	// ErrNoMoot when none does.
	Name(ctx context.Context, namespace string) (string, error)
}

// The schemes the liaison reaches gateways over.
const (
	schemeHTTP  = "http"
	schemeHTTPS = "https"
)

// ErrNoMoot means the namespace has no Moot, which the operator makes when a crew appears.
var ErrNoMoot = errors.New("the namespace has no Moot yet")

// ErrDoorStarting means the namespace's Moot has no door address yet.
var ErrDoorStarting = errors.New("the Moot's door has no address yet")

type k8sDoors struct{ reader client.Reader }

// NewDoors reads each namespace's Moot through the Kubernetes API.
func NewDoors(reader client.Reader) Doors { return &k8sDoors{reader: reader} }

// mootOfNamespace finds the Moot that owns a namespace: the one whose status.namespace names it. Moots
// are few and cluster scoped, so it reads them all and matches.
func (d *k8sDoors) mootOfNamespace(ctx context.Context, namespace string) (*kubemootv1alpha1.Moot, error) {
	var moots kubemootv1alpha1.MootList
	if err := d.reader.List(ctx, &moots); err != nil {
		return nil, fmt.Errorf("reading the Moot of namespace %s: %w", namespace, err)
	}
	for i := range moots.Items {
		if moots.Items[i].Status.Namespace == namespace {
			return &moots.Items[i], nil
		}
	}
	return nil, fmt.Errorf("namespace %s: %w", namespace, ErrNoMoot)
}

func (d *k8sDoors) Address(ctx context.Context, namespace string) (string, error) {
	moot, err := d.mootOfNamespace(ctx, namespace)
	switch {
	case err != nil:
		return "", err
	case moot.Status.DoorAddress == "":
		return "", fmt.Errorf("namespace %s: %w", namespace, ErrDoorStarting)
	}
	return moot.Status.DoorAddress, nil
}

// Name implements Doors: the name of the Moot that owns the namespace.
func (d *k8sDoors) Name(ctx context.Context, namespace string) (string, error) {
	moot, err := d.mootOfNamespace(ctx, namespace)
	if err != nil {
		return "", err
	}
	return moot.Name, nil
}

// Moots implements Doors: the address of each Moot's door, by the namespace the Moot owns. One whose
// door has no address yet is listed with "". A Moot with no namespace yet is not listed.
func (d *k8sDoors) Moots(ctx context.Context) (map[string]string, error) {
	var moots kubemootv1alpha1.MootList
	if err := d.reader.List(ctx, &moots); err != nil {
		return nil, fmt.Errorf("listing Moots: %w", err)
	}
	out := map[string]string{}
	for i := range moots.Items {
		if m := &moots.Items[i]; m.Status.Namespace != "" {
			out[m.Status.Namespace] = m.Status.DoorAddress
		}
	}
	return out, nil
}

// inClusterDoor is where the liaison reaches the door of namespace's Moot: an in-cluster Service of
// that namespace, over the scheme the liaison's own posture requires (https verified against the CA
// bundle, or plain http when the install serves none). The Moot's published address says which
// Service. The person's credential goes only to that Service: an address that names another host, a
// scheme other than http or https, or user information is not followed, so a status that was
// tampered with cannot send a credential elsewhere. An address that is the Service of a shared
// Gateway's route, which a client in the cluster does not use, reaches the namespace's door Service.
func inClusterDoor(address, namespace, scheme string) string {
	service, domain := DoorService, "svc"
	if u, err := url.Parse(address); err == nil && u.User == nil && (u.Scheme == schemeHTTP || u.Scheme == schemeHTTPS) {
		name, rest, found := strings.Cut(u.Hostname(), ".")
		ns, suffix, _ := strings.Cut(rest, ".")
		if found && name != "" && ns == namespace && (suffix == "svc" || suffix == "svc.cluster.local") {
			service, domain = name, suffix
		}
	}
	return scheme + "://" + service + "." + namespace + "." + domain
}
