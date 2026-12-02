package workload

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/kubemoot/kubemoot/moot-store/internal/store"
)

// Entry registers one ServiceAccount with the store. The installer or the Moot
// reconciler writes the registry; a ServiceAccount that is not in it is a
// stranger however valid its token. A ServiceAccount shared by two crews can
// be registered for only one, so each crew's agents run under their own.
type Entry struct {
	Namespace      string    `json:"namespace"`
	ServiceAccount string    `json:"serviceAccount"`
	Component      Component `json:"component"`
	Crew           string    `json:"crew,omitempty"`
}

// Registry maps the verified user name of a ServiceAccount to its entry.
type Registry struct {
	byUser map[string]Entry
}

// UserName is the Kubernetes user name of a ServiceAccount.
func UserName(namespace, serviceAccount string) string {
	return "system:serviceaccount:" + namespace + ":" + serviceAccount
}

// ParseRegistry reads {"callers": [Entry...]} and checks every entry.
func ParseRegistry(r io.Reader) (*Registry, error) {
	var doc struct {
		Callers []Entry `json:"callers"`
	}
	dec := json.NewDecoder(io.LimitReader(r, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("caller registry: %w", err)
	}
	reg := &Registry{byUser: make(map[string]Entry, len(doc.Callers))}
	for _, e := range doc.Callers {
		if err := e.validate(); err != nil {
			return nil, err
		}
		user := UserName(e.Namespace, e.ServiceAccount)
		if _, dup := reg.byUser[user]; dup {
			return nil, fmt.Errorf("caller registry: %s is listed twice", user)
		}
		reg.byUser[user] = e
	}
	return reg, nil
}

func (e Entry) validate() error {
	if e.Namespace == "" || e.ServiceAccount == "" {
		return errors.New("caller registry: an entry needs a namespace and a serviceAccount")
	}
	if !e.Component.Valid() {
		return fmt.Errorf("caller registry: %s: unknown component %q", e.ServiceAccount, e.Component)
	}
	if (e.Component == AgentRuntime) != (e.Crew != "") {
		return fmt.Errorf("caller registry: %s: an agent-runtime names its one crew and no other component does",
			e.ServiceAccount)
	}
	if e.Crew != "" && !store.ValidCrew(e.Crew) {
		return fmt.Errorf("caller registry: %s: %q is not a crew name", e.ServiceAccount, e.Crew)
	}
	return nil
}

// LoadRegistry reads the registry file.
func LoadRegistry(path string) (*Registry, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return ParseRegistry(f)
}

// Lookup finds the entry for a verified Kubernetes user name.
func (r *Registry) Lookup(user string) (Workload, bool) {
	e, ok := r.byUser[user]
	if !ok {
		return Workload{}, false
	}
	return Workload(e), true
}
