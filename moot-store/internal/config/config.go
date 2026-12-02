// Package config reads the service's settings from the environment. Every
// setting has a default that keeps the data rule's strictest reading: people
// data off, nothing kept longer than answering needs.
package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/kubemoot/kubemoot/moot-store/internal/store"
	"github.com/kubemoot/kubemoot/operator/pkg/identity"
)

// Environment variable names.
const (
	EnvAddr                  = "MOOT_STORE_ADDR"
	EnvBackend               = "MOOT_STORE_BACKEND"
	EnvPostgresDSNFile       = "MOOT_STORE_POSTGRES_DSN_FILE"
	EnvCallersFile           = "MOOT_STORE_CALLERS_FILE"
	EnvHashKeyFile           = "MOOT_STORE_HASH_KEY_FILE"
	EnvVectorDim             = "MOOT_STORE_VECTOR_DIM"
	EnvPeople                = "MOOT_STORE_PEOPLE"
	EnvConversationRetention = "MOOT_STORE_CONVERSATION_RETENTION"
	EnvPersonFactRetention   = "MOOT_STORE_PERSON_FACT_RETENTION"
	EnvFactTTL               = "MOOT_STORE_FACT_TTL"
	EnvMaxFacts              = "MOOT_STORE_MAX_FACTS"
	EnvMaxPersonFacts        = "MOOT_STORE_MAX_PERSON_FACTS"
	EnvTouchAfter            = "MOOT_STORE_TOUCH_AFTER"
	EnvMinSimilarity         = "MOOT_STORE_MIN_SIMILARITY"
	EnvSweepInterval         = "MOOT_STORE_SWEEP_INTERVAL"
	EnvTLSCertFile           = "MOOT_STORE_TLS_CERT_FILE"
	EnvTLSKeyFile            = "MOOT_STORE_TLS_KEY_FILE"
	EnvNamespace             = "MOOT_STORE_NAMESPACE"
	EnvPersonKeysFile        = "MOOT_STORE_PERSON_KEYS_FILE"
)

// Backends.
const (
	BackendNATS     = "nats"
	BackendPostgres = "postgres"
)

// Settings is everything the service reads.
type Settings struct {
	Addr          string
	Backend       string
	PostgresDSN   string
	CallersFile   string
	Store         store.Config
	SweepInterval time.Duration
	TLSCertFile   string
	TLSKeyFile    string
	// Namespace is the Moot's namespace, which a person assertion must name.
	Namespace string
	// PersonKeys are the PEM public keys the Moot's door signs person assertions with. Empty means
	// no agent runtime gets a person scope.
	PersonKeys []string
}

// Defaults of settings the contract has no default for.
const (
	DefaultAddr          = ":8080"
	DefaultCallersFile   = "/etc/moot-store/callers.json"
	DefaultHashKeyFile   = "/etc/moot-store/hash-key"
	DefaultPersonKeys    = "/etc/moot-store/person-keys/public.pem"
	DefaultVectorDim     = 768
	DefaultSweepInterval = 10 * time.Minute
	DefaultPersonFacts   = 30 * 24 * time.Hour
	DefaultFactTTL       = 365 * 24 * time.Hour
)

// ErrSettings is returned for a setting that cannot be used.
var ErrSettings = errors.New("moot-store settings")

// FromEnv reads the settings through getenv and readFile (os.Getenv and
// os.ReadFile in the binary, maps in a test).
func FromEnv(getenv func(string) string, readFile func(string) ([]byte, error)) (Settings, error) {
	e := &env{get: getenv}
	s := Settings{
		Addr:          e.str(EnvAddr, DefaultAddr),
		Backend:       e.str(EnvBackend, BackendNATS),
		CallersFile:   e.str(EnvCallersFile, DefaultCallersFile),
		SweepInterval: e.duration(EnvSweepInterval, DefaultSweepInterval),
		TLSCertFile:   e.str(EnvTLSCertFile, ""),
		TLSKeyFile:    e.str(EnvTLSKeyFile, ""),
		Namespace:     e.str(EnvNamespace, ""),
	}
	s.Store = store.Config{
		People:                e.boolean(EnvPeople, false),
		ConversationRetention: e.duration(EnvConversationRetention, 0),
		PersonFactRetention:   e.duration(EnvPersonFactRetention, DefaultPersonFacts),
		FactTTL:               e.duration(EnvFactTTL, DefaultFactTTL),
		MaxFacts:              e.integer(EnvMaxFacts, 0),
		MaxPersonFacts:        e.integer(EnvMaxPersonFacts, 0),
		TouchAfter:            e.duration(EnvTouchAfter, 0),
		MinSimilarity:         e.float(EnvMinSimilarity, 0),
		VectorDim:             e.integer(EnvVectorDim, DefaultVectorDim),
	}
	if e.err != nil {
		return Settings{}, e.err
	}
	return s.finish(e, readFile)
}

// finish reads the secrets and checks what depends on the backend.
func (s Settings) finish(e *env, readFile func(string) ([]byte, error)) (Settings, error) {
	key, err := readFile(e.str(EnvHashKeyFile, DefaultHashKeyFile))
	if err != nil {
		return Settings{}, fmt.Errorf("%w: the hash key: %w", ErrSettings, err)
	}
	s.Store.HashKey = []byte(strings.TrimSpace(string(key)))
	switch s.Backend {
	case BackendNATS:
	case BackendPostgres:
		dsn, err := readFile(e.str(EnvPostgresDSNFile, ""))
		if err != nil || strings.TrimSpace(string(dsn)) == "" {
			return Settings{}, fmt.Errorf("%w: the postgres backend needs %s", ErrSettings, EnvPostgresDSNFile)
		}
		s.PostgresDSN = strings.TrimSpace(string(dsn))
	default:
		return Settings{}, fmt.Errorf("%w: %s must be %s or %s", ErrSettings, EnvBackend, BackendNATS, BackendPostgres)
	}
	if err := s.readPersonKeys(e, readFile); err != nil {
		return Settings{}, err
	}
	if (s.TLSCertFile == "") != (s.TLSKeyFile == "") {
		return Settings{}, fmt.Errorf("%w: set both TLS files or neither", ErrSettings)
	}
	if err := s.Store.Validate(); err != nil {
		return Settings{}, err
	}
	return s, nil
}

// readPersonKeys reads the door's public keys. A missing file is no keys, which the service
// reports: an agent runtime then has no person scope. A file that holds no key, or a key set without
// the Moot's namespace to check assertions against, is a mistake worth stopping for.
func (s *Settings) readPersonKeys(e *env, readFile func(string) ([]byte, error)) error {
	data, err := readFile(e.str(EnvPersonKeysFile, DefaultPersonKeys))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("%w: the person assertion keys: %w", ErrSettings, err)
	}
	s.PersonKeys = identity.SplitPEMs(string(data))
	switch {
	case len(s.PersonKeys) == 0:
		return fmt.Errorf("%w: %s holds no PEM public key", ErrSettings, EnvPersonKeysFile)
	case s.Namespace == "":
		return fmt.Errorf("%w: person assertion keys need %s", ErrSettings, EnvNamespace)
	}
	return nil
}

// OS reads the settings from the process environment and the file system.
func OS() (Settings, error) { return FromEnv(os.Getenv, os.ReadFile) }

// env reads typed values and remembers the first malformed one.
type env struct {
	get func(string) string
	err error
}

func (e *env) raw(name string) string { return strings.TrimSpace(e.get(name)) }

func (e *env) fail(name, want string) {
	if e.err == nil {
		e.err = fmt.Errorf("%w: %s must be %s", ErrSettings, name, want)
	}
}

func (e *env) str(name, def string) string {
	if v := e.raw(name); v != "" {
		return v
	}
	return def
}

func (e *env) integer(name string, def int) int {
	v := e.raw(name)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		e.fail(name, "a whole number")
	}
	return n
}

func (e *env) float(name string, def float64) float64 {
	v := e.raw(name)
	if v == "" {
		return def
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		e.fail(name, "a number")
	}
	return f
}

func (e *env) boolean(name string, def bool) bool {
	v := e.raw(name)
	if v == "" {
		return def
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		e.fail(name, "true or false")
	}
	return b
}

func (e *env) duration(name string, def time.Duration) time.Duration {
	v := e.raw(name)
	if v == "" {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil || d < 0 {
		e.fail(name, "a duration such as 10m")
	}
	return d
}
