package liaison

import (
	"context"
	"fmt"
	"sort"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/kubemoot/kubemoot/crew-liaison/internal/accounts"
)

// mootDeclarations reads the connected accounts Moots declare. A Moot declares them for its whole
// namespace, so the party that uses an account, and that a person consents to, is the Moot: it is
// named "namespace/moot" wherever the accounts package names a crew. It is read on each call: the
// liaison caches nothing about who may use what, so a Moot edit takes effect at once.
type mootDeclarations struct {
	reader client.Reader
}

// NewDeclarations returns the accounts' declarations as the Moot resources state them.
func NewDeclarations(reader client.Reader) accounts.Declarations {
	return &mootDeclarations{reader: reader}
}

// MootKey is how the accounts package names a namespace's Moot: "namespace/moot". A namespace has one Moot,
// so the namespace alone identifies it.
func MootKey(namespace string) string { return namespace + "/" + mootKeyName }

// All implements accounts.Declarations: one entry per distinct service a name is declared for
// (its endpoints and token hosts), each with the Moots that declare it that way. Which entry
// the install may act on is the accounts package's decision, from the crews it allows.
func (d *mootDeclarations) All(ctx context.Context) ([]accounts.Declaration, error) {
	var moots kubemootv1alpha1.MootList
	if err := d.reader.List(ctx, &moots); err != nil {
		return nil, fmt.Errorf("listing Moots: %w", err)
	}
	sort.Slice(moots.Items, func(i, j int) bool {
		return moots.Items[i].Status.Namespace < moots.Items[j].Status.Namespace
	})
	byVariant := map[string]*accounts.Declaration{}
	var order []string
	for i := range moots.Items {
		m := &moots.Items[i]
		if m.Status.Namespace == "" || !m.DeletionTimestamp.IsZero() || m.Spec.Door == nil {
			continue
		}
		for _, a := range m.Spec.Door.ConnectedAccounts {
			fresh := declarationOf(a)
			key := fresh.Name + "\x00" + fresh.EndpointKey()
			decl, seen := byVariant[key]
			if !seen {
				decl = &fresh
				byVariant[key] = decl
				order = append(order, key)
			}
			decl.Crews = append(decl.Crews, MootKey(m.Status.Namespace))
		}
	}
	out := make([]accounts.Declaration, 0, len(order))
	for _, key := range order {
		out = append(out, *byVariant[key])
	}
	return out, nil
}

func declarationOf(a kubemootv1alpha1.ConnectedAccount) accounts.Declaration {
	return accounts.Declaration{
		Name: a.Name, DisplayName: a.DisplayName, Purpose: a.Purpose,
		Required: a.Usage != kubemootv1alpha1.ConnectedAccountOptional,
		Scopes:   a.Scopes, AuthorizeURL: a.AuthorizeURL, TokenURL: a.TokenURL,
		RevocationURL: a.RevocationURL, TokenHosts: a.TokenHosts,
	}
}

// Declared implements accounts.Declarations: the accounts one Moot ("namespace/moot") declares.
func (d *mootDeclarations) Declared(ctx context.Context, crew string) ([]accounts.Declaration, error) {
	all, err := d.All(ctx)
	if err != nil {
		return nil, err
	}
	var out []accounts.Declaration
	for _, decl := range all {
		for _, c := range decl.Crews {
			if c == crew {
				out = append(out, decl)
			}
		}
	}
	return out, nil
}
