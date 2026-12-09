package signin

import (
	"fmt"
	"os"
	"time"

	"github.com/kubemoot/kubemoot/operator/pkg/identity"
)

// HopSignerFromPEM builds the signer of hop assertions from PEM keys, the first of which signs
// and the rest of which only stay listed so a key can rotate. Empty keys are no signer (nil,
// nil): the liaison then asserts nobody to a crew. now is the clock, nil for the system's.
func HopSignerFromPEM(keys string, now func() time.Time) (*identity.HopSigner, error) {
	if keys == "" {
		return nil, nil
	}
	parsed, err := ParseSigningKeys(keys)
	if err != nil {
		return nil, err
	}
	return identity.NewHopSigner(parsed[0], hopIssuer, now)
}

// HopSignerFromEnv reads the hop keys file named by EnvHopKeysFile. It is independent of how the
// liaison verifies a person: the door's own OIDC identity, an accepted service token or any
// other verified caller is asserted with the same key. No file named is no signer.
func HopSignerFromEnv(getenv func(string) string, readFile func(string) ([]byte, error)) (*identity.HopSigner, error) {
	path := getenv(EnvHopKeysFile)
	if path == "" {
		return nil, nil
	}
	if readFile == nil {
		readFile = os.ReadFile
	}
	data, err := readFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", EnvHopKeysFile, err)
	}
	return HopSignerFromPEM(string(data), nil)
}
