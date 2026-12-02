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

// mootName is the name of every Moot: a namespace holds at most one.
const mootName = kubemootv1alpha1.MootName

// Crew is what a client may learn about a crew: where it is and what it is for.
type Crew struct {
	Name      string `json:"name"`
	Namespace string `json:"namespace"`
	// Moot is the Moot whose door the crew is asked through, empty for a crew in a namespace with
	// no Moot, which has a gateway of its own.
	Moot        string `json:"moot,omitempty"`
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

// NewLister lists the crews a caller may ask. A namespace with a Moot is listed by asking the
// Moot's door, which shows only the crews the caller may ask. A namespace with no Moot is listed
// from its Crew resources, each with a discussion gateway of its own.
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
	out := Listing{Crews: make([]Crew, 0, len(crews.Items))}
	for i := range crews.Items {
		c := &crews.Items[i]
		if _, moot := moots[c.Namespace]; moot || !hasGateway(c) || (namespace != "" && c.Namespace != namespace) {
			continue
		}
		out.Crews = append(out.Crews, Crew{
			Name: c.Name, Namespace: c.Namespace, Description: c.Spec.Description, Ready: c.Status.Ready,
		})
	}
	listed, unavailable := l.mootCrews(ctx, sortedKeys(moots), namespace)
	out.Crews = append(out.Crews, listed...)
	out.Unavailable = unavailable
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

// hasGateway is true when the crew deploys a discussion gateway (the CRD default).
func hasGateway(c *kubemootv1alpha1.Crew) bool {
	return c.Spec.Discussion == nil || c.Spec.Discussion.IsEnabled()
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
