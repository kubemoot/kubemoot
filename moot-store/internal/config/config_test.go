package config_test

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/kubemoot/kubemoot/moot-store/internal/config"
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

const (
	testHashKey   = "0123456789abcdef-hash-key"
	testNamespace = "team-a"
	testKeys      = "/keys"
)

var goodFiles = map[string]string{config.DefaultHashKeyFile: "0123456789abcdef-hash-key\n"}

func TestDefaultsKeepTheStrictestRule(t *testing.T) {
	s, err := config.FromEnv(env(nil), files(goodFiles))
	if err != nil {
		t.Fatal(err)
	}
	if s.Backend != config.BackendNATS || s.Store.People || s.Addr != ":8080" || s.Store.VectorDim != 768 ||
		s.SweepInterval != 10*time.Minute || string(s.Store.HashKey) != testHashKey {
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
	withDSN := map[string]string{config.DefaultHashKeyFile: testHashKey, "/dsn": " postgres://u@h/db \n"}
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

func TestThePersonKeyFileIsFollowedNotRead(t *testing.T) {
	s, err := config.FromEnv(env(map[string]string{config.EnvNamespace: testNamespace}), files(goodFiles))
	if err != nil || s.PersonKeysFile != config.DefaultPersonKeys || s.Namespace != testNamespace {
		t.Fatalf("the default file: %+v %v", s, err)
	}
	s, err = config.FromEnv(env(map[string]string{config.EnvNamespace: testNamespace, config.EnvPersonKeysFile: testKeys}),
		files(goodFiles))
	if err != nil || s.PersonKeysFile != testKeys {
		t.Fatalf("a named file: %+v %v", s, err)
	}
	if _, err = config.FromEnv(env(map[string]string{config.EnvPersonKeysFile: testKeys}), files(goodFiles)); !errors.Is(err, config.ErrSettings) {
		t.Fatalf("keys without a namespace to check assertions against: %v", err)
	}
}
