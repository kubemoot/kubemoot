package conformance

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
)

// The environment variables FromEnv reads.
const (
	EnvURL         = "KUBEMOOT_CONFORMANCE_STORE_URL"
	EnvCrewA       = "KUBEMOOT_CONFORMANCE_CREW_A"
	EnvCrewAToken  = "KUBEMOOT_CONFORMANCE_CREW_A_TOKEN"
	EnvCrewB       = "KUBEMOOT_CONFORMANCE_CREW_B"
	EnvCrewBToken  = "KUBEMOOT_CONFORMANCE_CREW_B_TOKEN"
	EnvGateway     = "KUBEMOOT_CONFORMANCE_GATEWAY_TOKEN"
	EnvOperator    = "KUBEMOOT_CONFORMANCE_OPERATOR_TOKEN"
	EnvAssertionAt = "KUBEMOOT_CONFORMANCE_ASSERTION_URL"
)

// FromEnv reads the configuration of a store that is already running. It returns false when EnvURL is not
// set, so a test can skip. EnvAssertionAt is optional: the address of a service that answers GET with
// the door's assertion for the principal in the query string (the development store serves one at
// /dev/assertion). Without it the checks that need an assertion are skipped.
func FromEnv() (Config, bool, error) {
	base := os.Getenv(EnvURL)
	if base == "" {
		return Config{}, false, nil
	}
	cfg := Config{
		URL:      strings.TrimRight(base, "/"),
		CrewA:    Caller{Token: os.Getenv(EnvCrewAToken), Crew: os.Getenv(EnvCrewA)},
		CrewB:    Caller{Token: os.Getenv(EnvCrewBToken), Crew: os.Getenv(EnvCrewB)},
		Gateway:  os.Getenv(EnvGateway),
		Operator: os.Getenv(EnvOperator),
	}
	for name, v := range map[string]string{EnvCrewA: cfg.CrewA.Crew, EnvCrewAToken: cfg.CrewA.Token,
		EnvCrewB: cfg.CrewB.Crew, EnvCrewBToken: cfg.CrewB.Token, EnvGateway: cfg.Gateway, EnvOperator: cfg.Operator} {
		if v == "" {
			return Config{}, true, fmt.Errorf("%s is set, so %s must be set too", EnvURL, name)
		}
	}
	if at := os.Getenv(EnvAssertionAt); at != "" {
		cfg.Assertion = assertionFrom(at)
	}
	return cfg, true, nil
}

// assertionFrom asks the service at base for the assertion of a principal.
func assertionFrom(base string) func(string) (string, error) {
	return func(principal string) (string, error) {
		resp, err := http.Get(base + "?principal=" + url.QueryEscape(principal) + "&conversation=conformance")
		if err != nil {
			return "", err
		}
		defer func() { _ = resp.Body.Close() }()
		raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
		if err != nil || resp.StatusCode != http.StatusOK {
			return "", fmt.Errorf("the assertion service answered %d: %v", resp.StatusCode, err)
		}
		return strings.TrimSpace(string(raw)), nil
	}
}
