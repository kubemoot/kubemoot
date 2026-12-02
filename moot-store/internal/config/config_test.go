package config_test

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/kubemoot/kubemoot/moot-store/internal/config"
	"github.com/kubemoot/kubemoot/operator/pkg/identity"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func files(m map[string]string) func(string) ([]byte, error) {
	return func(p string) ([]byte, error) {
		if v, ok := m[p]; ok {
			return []byte(v), nil
		}
		return nil, os.ErrNotExist
	}
}

var goodFiles = map[string]string{config.DefaultHashKeyFile: "0123456789abcdef-hash-key\n"}

func TestDefaultsKeepTheStrictestRule(t *testing.T) {
	s, err := config.FromEnv(env(nil), files(goodFiles))
	if err != nil {
		t.Fatal(err)
	}
	if s.Backend != config.BackendNATS || s.Store.People || s.Addr != ":8080" || s.Store.VectorDim != 768 ||
		s.SweepInterval != 10*time.Minute || string(s.Store.HashKey) != "0123456789abcdef-hash-key" {
		t.Fatalf("defaults: %+v", s)
	}
}

func TestSettingsAreRead(t *testing.T) {
	s, err := config.FromEnv(env(map[string]string{
		config.EnvPeople: "true", config.EnvVectorDim: "1024", config.EnvConversationRetention: "720h",
		config.EnvMaxFacts:      "99",
		config.EnvMinSimilarity: "0.4", config.EnvTLSCertFile: "/c",
		config.EnvTLSKeyFile: "/k",
	}), files(goodFiles))
	if err != nil {
		t.Fatal(err)
	}
	if !s.Store.People || s.Store.VectorDim != 1024 || s.Store.ConversationRetention != 720*time.Hour ||
		s.Store.MaxFacts != 99 ||
		s.Store.MinSimilarity != 0.4 {
		t.Fatalf("settings: %+v", s)
	}
}

func TestPostgresNeedsItsDSN(t *testing.T) {
	e := env(map[string]string{config.EnvBackend: "postgres", config.EnvPostgresDSNFile: "/dsn"})
	if _, err := config.FromEnv(e, files(goodFiles)); !errors.Is(err, config.ErrSettings) {
		t.Fatalf("a missing DSN file: %v", err)
	}
	withDSN := map[string]string{config.DefaultHashKeyFile: "0123456789abcdef-hash-key", "/dsn": " postgres://u@h/db \n"}
	s, err := config.FromEnv(e, files(withDSN))
	if err != nil || s.PostgresDSN != "postgres://u@h/db" {
		t.Fatalf("dsn: %+v %v", s, err)
	}
}

func TestBadSettingsAreRefused(t *testing.T) {
	cases := map[string]map[string]string{
		"unknown backend":     {config.EnvBackend: "mysql"},
		"number not a number": {config.EnvVectorDim: "many"},
		"float not a float":   {config.EnvMinSimilarity: "high"},
		"bool not a bool":     {config.EnvPeople: "maybe"},
		"negative duration":   {config.EnvFactTTL: "-1h"},
		"duration not one":    {config.EnvSweepInterval: "soon"},
		"cert without key":    {config.EnvTLSCertFile: "/c"},
		"dimension zero":      {config.EnvVectorDim: "0"},
	}
	for name, m := range cases {
		if _, err := config.FromEnv(env(m), files(goodFiles)); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	if _, err := config.FromEnv(env(nil), files(nil)); err == nil || !strings.Contains(err.Error(), "hash key") {
		t.Errorf("no hash key file: %v", err)
	}
	if _, err := config.FromEnv(env(nil), files(map[string]string{config.DefaultHashKeyFile: "short"})); err == nil {
		t.Error("a short hash key is refused")
	}
}

func TestPersonKeysAreOptionalAndNeedTheNamespace(t *testing.T) {
	_, pub, err := identity.PersonKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	s, err := config.FromEnv(env(nil), files(goodFiles))
	if err != nil || len(s.PersonKeys) != 0 {
		t.Fatalf("no key file is no keys: %+v %v", s, err)
	}
	with := map[string]string{config.DefaultHashKeyFile: "0123456789abcdef-hash-key", config.DefaultPersonKeys: pub + pub}
	s, err = config.FromEnv(env(map[string]string{config.EnvNamespace: "team-a"}), files(with))
	if err != nil || len(s.PersonKeys) != 2 || s.Namespace != "team-a" {
		t.Fatalf("two keys rotate: %+v %v", s, err)
	}
	if _, err = config.FromEnv(env(nil), files(with)); !errors.Is(err, config.ErrSettings) {
		t.Fatalf("keys without a namespace: %v", err)
	}
	empty := map[string]string{config.DefaultHashKeyFile: "0123456789abcdef-hash-key", config.DefaultPersonKeys: "nope"}
	if _, err = config.FromEnv(env(map[string]string{config.EnvNamespace: "team-a"}), files(empty)); !errors.Is(err, config.ErrSettings) {
		t.Fatalf("a file with no key: %v", err)
	}
}
