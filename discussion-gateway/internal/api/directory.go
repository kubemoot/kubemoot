package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/dynamic"

	"github.com/kubemoot/kubemoot/operator/pkg/identity"
)

// ErrCrewNotFound means the namespace has no such crew.
var ErrCrewNotFound = errors.New("crew not found")

// Crew is what the door knows of one crew of its namespace.
type Crew struct {
	Name        string
	Description string
	// Enabled is false for a crew that spec.discussion.enabled takes out of the door.
	Enabled bool
	Ready   bool
	Phase   string
	// Restrict is the crew's own narrowing of who may ask it, nil when it declares none.
	Restrict *identity.Restriction
}

// CrewDirectory is the namespace's crews, read when asked: a crew's own restriction takes effect
// on the next request, and a crew that is gone is refused at once.
type CrewDirectory interface {
	Get(ctx context.Context, name string) (Crew, error)
	List(ctx context.Context) ([]Crew, error)
}

// CrewWatcher is a CrewDirectory that says when a crew of the namespace changed, so a call waiting on a crew
// reads its state again at that moment and not after a time. Changes sends once when it begins, so a change
// between a read and the watch is not missed, and again on each change, until ctx ends.
type CrewWatcher interface {
	Changes(ctx context.Context) (<-chan struct{}, error)
}

var crewsGVR = schema.GroupVersionResource{Group: "kubemoot.ai", Version: "v1alpha1", Resource: "crews"}

// KubeCrews reads a namespace's Crews from the Kubernetes API.
type KubeCrews struct {
	client    dynamic.Interface
	namespace string
}

// NewKubeCrews returns a directory over the Crews of namespace.
func NewKubeCrews(client dynamic.Interface, namespace string) *KubeCrews {
	return &KubeCrews{client: client, namespace: namespace}
}

// Get implements CrewDirectory.
func (k *KubeCrews) Get(ctx context.Context, name string) (Crew, error) {
	obj, err := k.client.Resource(crewsGVR).Namespace(k.namespace).Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return Crew{}, ErrCrewNotFound
	}
	if err != nil {
		return Crew{}, err
	}
	return crewOf(obj)
}

// List implements CrewDirectory, sorted by name.
func (k *KubeCrews) List(ctx context.Context) ([]Crew, error) {
	list, err := k.client.Resource(crewsGVR).Namespace(k.namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	out := make([]Crew, 0, len(list.Items))
	for i := range list.Items {
		c, err := crewOf(&list.Items[i])
		if err != nil {
			// A crew whose restriction cannot be read is listed as not served, so one bad crew
			// neither hides the others nor is offered to anyone.
			c = Crew{Name: list.Items[i].GetName()}
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// crewOf reads the fields the door uses. A restriction that cannot be read is an error, never an
// absent restriction: a crew that meant to narrow must not be served wide.
func crewOf(obj *unstructured.Unstructured) (Crew, error) {
	c := Crew{Name: obj.GetName(), Enabled: true}
	c.Description, _, _ = unstructured.NestedString(obj.Object, "spec", "description")
	if enabled, found, _ := unstructured.NestedBool(obj.Object, "spec", "discussion", "enabled"); found {
		c.Enabled = enabled
	}
	c.Ready, _, _ = unstructured.NestedBool(obj.Object, "status", "ready")
	c.Phase, _, _ = unstructured.NestedString(obj.Object, "status", "phase")
	if !obj.GetDeletionTimestamp().IsZero() {
		c.Enabled = false
	}
	raw, found, err := unstructured.NestedMap(obj.Object, "spec", "discussion", "restrictTo")
	if err != nil {
		return Crew{}, restrictToError(c.Name, err)
	}
	if !found {
		return c, nil
	}
	data, err := json.Marshal(raw)
	if err != nil {
		return Crew{}, restrictToError(c.Name, err)
	}
	var r identity.Restriction
	if err := json.Unmarshal(data, &r); err != nil {
		return Crew{}, restrictToError(c.Name, err)
	}
	if r.Empty() {
		return Crew{}, fmt.Errorf("crew %s: restrictTo names neither issuerGroups nor connectedAccount", c.Name)
	}
	c.Restrict = &r
	return c, nil
}

// restrictToError names the crew whose restrictTo could not be read.
func restrictToError(crew string, err error) error {
	return fmt.Errorf("crew %s: restrictTo: %w", crew, err)
}

// Changes implements CrewWatcher over a watch of the namespace's Crews. A watch the API server ends is made
// again, and each new watch sends once, so the state is read again after any gap.
func (k *KubeCrews) Changes(ctx context.Context) (<-chan struct{}, error) {
	return watchWakeups(ctx, func(ctx context.Context) (watch.Interface, error) {
		return k.client.Resource(crewsGVR).Namespace(k.namespace).Watch(ctx, metav1.ListOptions{})
	})
}

// watchWakeups turns the watch that open makes into wake-ups: one when it begins and one per event, until ctx
// ends. A watch the API server ends is opened again, trying until it can or ctx ends, and the new watch sends
// once, so a change in the gap is not missed. The wait between tries is a safety net for an API server that
// cannot be reached, and decides nothing else.
func watchWakeups(ctx context.Context, open func(context.Context) (watch.Interface, error)) (<-chan struct{}, error) {
	first, err := open(ctx)
	if err != nil {
		return nil, err
	}
	out := make(chan struct{}, 1)
	go func() {
		defer close(out)
		for w := first; w != nil; w = reopen(ctx, open) {
			wake(out)
			for range w.ResultChan() {
				wake(out)
			}
			w.Stop()
		}
	}()
	return out, nil
}

// reopen opens a watch again, or returns nil when ctx ends first.
func reopen(ctx context.Context, open func(context.Context) (watch.Interface, error)) watch.Interface {
	for ctx.Err() == nil {
		if w, err := open(ctx); err == nil {
			return w
		}
		select {
		case <-ctx.Done():
		case <-time.After(watchRetry):
		}
	}
	return nil
}

// watchRetry is how long a failed re-watch waits before it tries again.
const watchRetry = time.Second

// wake queues one wake-up; one already queued says the same thing.
func wake(out chan<- struct{}) {
	select {
	case out <- struct{}{}:
	default:
	}
}
