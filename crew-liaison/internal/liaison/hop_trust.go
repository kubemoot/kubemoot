package liaison

import (
	"context"
	"errors"
	"fmt"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/identity"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// HopTrust says whether the door of a namespace (its Moot) lists this liaison as a trusted hop.
// Only a door that does is sent an assertion of a person the liaison verified; every other door
// keeps today's path, with the person's own token passed on unchanged.
type HopTrust interface {
	Trusts(ctx context.Context, namespace string) (bool, error)
}

type k8sHopTrust struct {
	reader client.Reader
	signer *identity.HopSigner
}

// NewHopTrust reads the Moot of a namespace for each decision, so a Moot whose trustedHops
// changes is followed on the next call with no restart and no timer. The hop matches when the
// Moot lists it under the name the signer asserts as and one of the listed public keys is the
// key that signs now. The key is compared, not only the name, because a door that lists the
// name with another key refuses every assertion; a name alone would send those the person's
// assertion in place of the token that works. The Moot is the door a crew is asked through.
func NewHopTrust(reader client.Reader, signer *identity.HopSigner) HopTrust {
	return &k8sHopTrust{reader: reader, signer: signer}
}

// ErrManyMoots means two or more Moots claim one namespace, so which door a crew is asked through
// is not known and no trust is decided.
var ErrManyMoots = errors.New("more than one Moot owns the namespace")

// Trusts reads the Moots and needs exactly one to own the namespace: none is no trust (the
// person's token goes on), two or more is an error. The liaison's cluster client is not cached, so
// there is no field index to look the Moot up by; Moots are few and cluster scoped, so one list is
// read per decision, as the door lookup does.
func (t *k8sHopTrust) Trusts(ctx context.Context, namespace string) (bool, error) {
	var moots kubemootv1alpha1.MootList
	if err := t.reader.List(ctx, &moots); err != nil {
		return false, fmt.Errorf("checking whether the door of namespace %s trusts the liaison: %w", namespace, err)
	}
	var owners []*kubemootv1alpha1.Moot
	for i := range moots.Items {
		if moots.Items[i].Status.Namespace == namespace {
			owners = append(owners, &moots.Items[i])
		}
	}
	switch len(owners) {
	case 0:
		return false, nil
	case 1:
		return t.listed(owners[0].Spec.Door.EffectiveAccess().TrustedHops), nil
	}
	log.Info("More than one Moot owns a namespace; not asserting to it", "namespace", namespace, "moots", len(owners))
	return false, fmt.Errorf("namespace %s: %w", namespace, ErrManyMoots)
}

// listed reports whether hops names this liaison with the key that signs now.
func (t *k8sHopTrust) listed(hops []kubemootv1alpha1.TrustedHop) bool {
	for _, hop := range hops {
		if hop.Name != t.signer.Issuer() {
			continue
		}
		for _, text := range hop.PublicKeys {
			pub, err := identity.ParseHopPublicKey(text)
			if err != nil {
				continue
			}
			if kid, err := identity.KeyThumbprint(pub); err == nil && kid == t.signer.KeyID() {
				return true
			}
		}
	}
	return false
}
