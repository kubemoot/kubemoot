package liaison

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/kubemoot/kubemoot/operator/pkg/identity"
)

// requireDoor puts the door's own access tokens in front of the other credentials on /mcp. A
// door token that checks out makes its holder the caller and goes straight to direct; one that
// does not (expired, another audience, an unknown key) is refused and never tried as anything
// else. A request with no door token goes to fallback (the shared token and Kubernetes
// tokens) when the install has one, and is otherwise refused: with the door's identity on, an
// open /mcp is never the default.
func requireDoor(front *SignInFront, fallbackExists bool, direct, fallback http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, err := front.Verifier.Verify(r)
		switch {
		case err == nil:
			ctx := identity.WithCaller(r.Context(), identity.Caller{
				Principal: identity.PrincipalOf(identity.Hasher{}, id), Identity: id,
			})
			direct.ServeHTTP(w, r.WithContext(withAsserter(ctx, front.Hop, id)))
		case errors.Is(err, identity.ErrNoCredential) && fallbackExists:
			fallback.ServeHTTP(w, r)
		case errors.Is(err, identity.ErrNoCredential):
			refuse(w, identity.ErrInvalid, front.ResourceMetadataURL)
		default:
			refuse(w, err, front.ResourceMetadataURL)
		}
	})
}

type asserterKey struct{}

// asserter signs, for one request, the assertion of the person the door signed in.
type asserter struct {
	signer *identity.HopSigner
	// user is the name asserted: "door:<subject>" for a person the door signed in, "<service>:<subject>"
	// for one a service verified, so the two never share a name.
	user string
	// account is the door person's own subject, the key of their connected accounts and what is
	// checked against the gateway's rules before the prefix is added.
	account string
	groups  []string
	// door is true for a person the door's own sign-in signed in: only that person has accounts,
	// and they are asserted to every crew, since they hold no token a crew could use.
	door bool
	// trust decides, for any other person, which crews are asserted to; the rest keep the token.
	trust HopTrust
}

// asserts reports whether the call to namespace's door carries an assertion of this person. A
// person the door signed in always does. A person a service verified does only when that
// namespace's Moot lists this liaison as a trusted hop; otherwise their own token goes on.
func (a asserter) asserts(ctx context.Context, namespace string) (bool, error) {
	if a.door {
		return true, nil
	}
	return a.trust.Trusts(ctx, namespace)
}

// doorPersonPrefix starts the asserted name of a person the door's own sign-in signed in. A
// service's name is a DNS label, so it can never be "door:..." through a colon in its name; the
// name "door" itself is refused at startup (CheckServiceNames).
const doorPersonPrefix = "door:"

// reservedServiceName is the service name the door's people use.
const reservedServiceName = "door"

// withAsserter carries who the door signed in, so the call to a crew's gateway can assert
// them. Without a hop key the context is unchanged and no credential reaches the gateway.
func withAsserter(ctx context.Context, signer *identity.HopSigner, id *identity.Identity) context.Context {
	if signer == nil {
		return ctx
	}
	return context.WithValue(ctx, asserterKey{}, asserter{
		signer: signer, user: doorPersonPrefix + id.Subject, account: id.Subject, groups: id.Groups, door: true,
	})
}

// withVerifiedAsserter carries a person some other verifier of the liaison vouched for (a
// service that accepted their own token), so the call to a crew's gateway asserts them too.
// The asserted name is the verifier's name and the subject, so two services' people never
// collide and the crew's principal says which service vouched, and only to the crews whose
// door lists this liaison as a trusted hop (trust); the others get the person's own token. A Kubernetes caller keeps
// presenting their own token, an anonymous caller (no identity) is never asserted, and without
// a hop key the context is unchanged.
func withVerifiedAsserter(ctx context.Context, signer *identity.HopSigner, trust HopTrust,
	id *identity.Identity) context.Context {
	if signer == nil || trust == nil || id == nil || id.Issuer == identity.IssuerKubernetes || id.Subject == "" {
		return ctx
	}
	user := id.Issuer + ":" + id.Subject
	return context.WithValue(ctx, asserterKey{}, asserter{signer: signer, user: user, groups: id.Groups, trust: trust})
}

// credentialFor is the bearer token to present to the gateway of one crew for ctx: a fresh
// assertion for a person the door signed in, else the token the caller presented ("" for none).
// The assertion names this crew's gateway alone and lives a minute. A person who cannot be
// asserted (a name or group the gateway would refuse) is an error: the question is not sent
// with no credential, which a crew that accepts anonymous callers would answer as anonymous.
func credentialFor(ctx context.Context, namespace, crew string) (string, error) {
	return hopCredential(ctx, namespace, identity.HopAudience(namespace, crew), "crew "+namespace+"/"+crew)
}

// hopCredential is the credential for a gateway whose assertions are for audience: a fresh
// assertion for a person the door signed in, else the token the caller presented ("" for none).
// what names the audience in the error.
func hopCredential(ctx context.Context, namespace, audience, what string) (string, error) {
	if p, ok := ctx.Value(pinnedKey{}).(pinned); ok && p.audience == audience {
		return p.token, nil
	}
	a, ok := ctx.Value(asserterKey{}).(asserter)
	if !ok {
		return credentialFrom(ctx), nil
	}
	asserted, err := a.asserts(ctx, namespace)
	if err != nil {
		return "", err
	}
	if !asserted {
		return credentialFrom(ctx), nil
	}
	if a.door {
		// The gateway's rules apply to the person's own name, not only to the prefixed one.
		if err := identity.ValidateAsserted(a.account, a.groups); err != nil {
			return "", fmt.Errorf("you cannot be asserted to %s: %w", what, err)
		}
	}
	token, err := a.signer.Assert(audience, a.user, a.groups)
	if err != nil {
		return "", fmt.Errorf("you cannot be asserted to %s: %w", what, err)
	}
	return token, nil
}

// doorUserOf is the user name the door signed in for this request, and false for a caller the
// door did not sign in (a service token, a Kubernetes token): only a door person has accounts.
func doorUserOf(ctx context.Context) (string, bool) {
	a, ok := ctx.Value(asserterKey{}).(asserter)
	if !ok || a.account == "" || !a.door {
		return "", false
	}
	return a.account, true
}

// credentialForMoot is credentialFor for a request that names no crew, such as listing a Moot's
// crews or conversations: the assertion names the namespace's door alone.
func credentialForMoot(ctx context.Context, namespace string) (string, error) {
	return hopCredential(ctx, namespace, identity.HopMootAudience(namespace), "the door of namespace "+namespace)
}

type pinnedKey struct{}

// pinned is a credential already decided for one audience, so a ticket's question and its
// stream use one trust decision and one assertion.
type pinned struct{ audience, token string }

// withPinnedCredential makes every credential for audience in ctx the token given.
func withPinnedCredential(ctx context.Context, audience, token string) context.Context {
	return context.WithValue(ctx, pinnedKey{}, pinned{audience: audience, token: token})
}

// CheckServiceNames refuses a service token list that names a service "door", which would let a
// service's people share asserted names with the door's own. Names with a colon are already
// refused by the list's own validation (a name is a DNS label). Empty is no list.
func CheckServiceNames(raw string) error {
	configs, err := identity.ParseServiceTokens(raw)
	if err != nil {
		return err
	}
	for _, c := range configs {
		if c.Name == reservedServiceName || strings.Contains(c.Name, ":") {
			return fmt.Errorf("service token name %q is not allowed: %q is the door's own people and a name has no colon",
				c.Name, reservedServiceName)
		}
	}
	return nil
}
