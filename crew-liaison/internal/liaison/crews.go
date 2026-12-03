package liaison

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// mootKeyName is the suffix of the key the accounts package knows a namespace's Moot by, "namespace/moot".
// The key is derived from the namespace alone (a door's ServiceAccount names no Moot), so it is not the
// Moot's own name, which the cluster holds.
const mootKeyName = "moot"

// Crew is what a client may learn about a crew: where it is and what it is for.
type Crew struct {
	Name      string `json:"name"`
	Namespace string `json:"namespace"`
	// Moot is the name of the Moot whose door the crew is asked through: the one that owns its namespace.
	Moot        string `json:"moot"`
	Description string `json:"description,omitempty"`
	Ready       bool   `json:"ready"`
}

// Listing is the crews a caller may ask, and the Moots whose crews could not be listed.
type Listing struct {
	Crews []Crew
	// Unavailable names each namespace whose Moot door could not be asked for its crews, with why.
	// Its crews are missing from Crews: they are not known to be absent.
	Unavailable []string
}

// Lister finds the crews a liaison may front.
type Lister interface {
	// List is the crews the caller may ask, in one namespace or, with "", in every namespace.
	List(ctx context.Context, namespace string) (Listing, error)
}

type k8sLister struct {
	reader client.Reader
	doors  Doors
	gate   *Gateway
}

// NewLister lists the crews a caller may ask by asking each namespace's Moot's door, which shows
// only the crews the caller may ask. A namespace that holds crews and whose Moot is not there yet
// is reported unavailable, never listed from its Crew resources.
func NewLister(reader client.Reader, doors Doors, gateway *Gateway) Lister {
	return &k8sLister{reader: reader, doors: doors, gate: gateway}
}

func (l *k8sLister) List(ctx context.Context, namespace string) (Listing, error) {
	moots, err := l.doors.Moots(ctx)
	if err != nil {
		return Listing{}, err
	}
	var crews kubemootv1alpha1.CrewList
	if err := l.reader.List(ctx, &crews); err != nil {
		return Listing{}, fmt.Errorf("listing crews: %w", err)
	}
	out := Listing{Crews: []Crew{}}
	for _, ns := range namespacesWithoutMoot(crews.Items, moots, namespace) {
		out.Unavailable = append(out.Unavailable, fmt.Sprintf("%s: %s", ns, ErrNoMoot))
	}
	listed, unavailable := l.mootCrews(ctx, sortedKeys(moots), namespace)
	out.Crews = append(out.Crews, listed...)
	out.Unavailable = append(out.Unavailable, unavailable...)
	return out, nil
}

// mootCrews asks the door of each Moot (only the one in only, when it is not empty) for its crews,
// all at once, so one door that is slow or down delays no other. A door that cannot be asked is
// named, with why, and its crews are missing from the answer, not known to be absent.
func (l *k8sLister) mootCrews(ctx context.Context, namespaces []string, only string) ([]Crew, []string) {
	type answer struct {
		crews []Crew
		err   error
	}
	var asked []string
	for _, ns := range namespaces {
		if only == "" || ns == only {
			asked = append(asked, ns)
		}
	}
	answers := make([]answer, len(asked))
	var wg sync.WaitGroup
	for i, ns := range asked {
		wg.Add(1)
		go func() {
			defer wg.Done()
			answers[i].crews, answers[i].err = l.gate.MootCrews(ctx, ns)
		}()
	}
	wg.Wait()
	var crews []Crew
	var unavailable []string
	for i, a := range answers {
		if a.err != nil {
			log.Info("Could not list a Moot's crews", "namespace", asked[i], "error", a.err.Error())
			unavailable = append(unavailable, fmt.Sprintf("%s: %s", asked[i], a.err))
			continue
		}
		crews = append(crews, a.crews...)
	}
	return crews, unavailable
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// namespacesWithoutMoot are the namespaces (only one when only is not empty) that hold crews and no
// Moot, in name order.
func namespacesWithoutMoot(crews []kubemootv1alpha1.Crew, moots map[string]string, only string) []string {
	seen := map[string]bool{}
	var out []string
	for i := range crews {
		ns := crews[i].Namespace
		if _, ok := moots[ns]; ok || seen[ns] || (only != "" && ns != only) {
			continue
		}
		seen[ns] = true
		out = append(out, ns)
	}
	sort.Strings(out)
	return out
}

// find resolves a crew by name, and by namespace when the name is not unique.
func find(crews []Crew, name, namespace string) (Crew, error) {
	var matches []Crew
	for _, c := range crews {
		if c.Name == name && (namespace == "" || c.Namespace == namespace) {
			matches = append(matches, c)
		}
	}
	switch len(matches) {
	case 1:
		return matches[0], nil
	case 0:
		return Crew{}, fmt.Errorf("no crew named %q%s; call list_crews for the crews available", name, inNamespace(namespace))
	default:
		return Crew{}, fmt.Errorf("crew %q exists in %d namespaces; pass namespace to choose one", name, len(matches))
	}
}

func inNamespace(namespace string) string {
	if namespace == "" {
		return ""
	}
	return " in namespace " + namespace
}

// findCrew lists the crews and resolves one by name, and by namespace when the name is not
// unique. A crew that is not listed may sit in a Moot whose door could not be asked, and the
// error says so rather than call it unknown.
func (s *Service) findCrew(ctx context.Context, name, namespace string) (Crew, error) {
	listing, err := s.crews.List(ctx, namespace)
	if err != nil {
		return Crew{}, err
	}
	crew, err := find(listing.Crews, name, namespace)
	if err != nil && len(listing.Unavailable) > 0 {
		return Crew{}, fmt.Errorf("%w (these Moots could not be listed: %s)", err, strings.Join(listing.Unavailable, "; "))
	}
	return crew, err
}
