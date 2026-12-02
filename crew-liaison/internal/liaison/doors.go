package liaison

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Doors says where a namespace's door is. A namespace with a Moot has one door, the Moot's, and
// the Moot's status holds its address; a namespace with no Moot has a gateway for each crew.
type Doors interface {
	// Address is the door address the Moot of namespace publishes in status.doorAddress, and ""
	// when the namespace has no Moot (or its Moot is being deleted), so each crew has its own
	// gateway. An error means the Moot could not be read, or has no door yet: a failed read is
	// never "no Moot", which would send a question to a gateway that is not there.
	Address(ctx context.Context, namespace string) (string, error)
	// Moots is the door address of every live Moot, by namespace, read once.
	Moots(ctx context.Context) (map[string]string, error)
}

// The schemes the liaison reaches gateways over.
const (
	schemeHTTP  = "http"
	schemeHTTPS = "https"
)

// ErrDoorStarting means the namespace's Moot has no door address yet.
var ErrDoorStarting = errors.New("the Moot's door has no address yet")

type k8sDoors struct{ reader client.Reader }

// NewDoors reads each namespace's Moot through the Kubernetes API.
func NewDoors(reader client.Reader) Doors { return &k8sDoors{reader: reader} }

func (d *k8sDoors) Address(ctx context.Context, namespace string) (string, error) {
	moot := &kubemootv1alpha1.Moot{}
	err := d.reader.Get(ctx, types.NamespacedName{Namespace: namespace, Name: kubemootv1alpha1.MootName}, moot)
	switch {
	case apierrors.IsNotFound(err):
		return "", nil
	case err != nil:
		return "", fmt.Errorf("reading the Moot of namespace %s: %w", namespace, err)
	case !moot.DeletionTimestamp.IsZero():
		return "", nil
	case moot.Status.DoorAddress == "":
		return "", fmt.Errorf("namespace %s: %w", namespace, ErrDoorStarting)
	}
	return moot.Status.DoorAddress, nil
}

// Moots implements Doors: the address of each live Moot's door, by namespace. A Moot that is
// being deleted is left out, and one whose door has no address yet is listed with "".
func (d *k8sDoors) Moots(ctx context.Context) (map[string]string, error) {
	var moots kubemootv1alpha1.MootList
	if err := d.reader.List(ctx, &moots); err != nil {
		return nil, fmt.Errorf("listing Moots: %w", err)
	}
	out := map[string]string{}
	for i := range moots.Items {
		m := &moots.Items[i]
		if m.Name == mootName && m.DeletionTimestamp.IsZero() {
			out[m.Namespace] = m.Status.DoorAddress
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
