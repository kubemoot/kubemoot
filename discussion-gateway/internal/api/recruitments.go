package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"time"

	authorizationv1 "k8s.io/api/authorization/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/dynamic"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/bus"
	"github.com/kubemoot/kubemoot/operator/pkg/identity"
)

// A request for help that waits for a person is decided here, and only here: the door records the decision
// on the request's status from what it verified of the caller, never from a header or a body field. The mode
// was written by the operator when the request began to wait: asker (the person whose question caused it) or
// admin (a caller who may update the Moot).

const (
	maxDecisionBody  = 1 << 10
	phaseNeedsAnswer = "NeedsApproval"
	modeAsker        = "asker"
	modeAdmin        = "admin"
	resourceMoots    = "moots"
)

// ErrRecruitmentNotFound means the namespace has no such request.
var ErrRecruitmentNotFound = errors.New("recruitment not found")

// ErrRecruitmentDecided means the request is not waiting for a decision.
var ErrRecruitmentDecided = errors.New("recruitment is not waiting for a decision")

// Recruitment is what the door knows of one request for help.
type Recruitment struct {
	Name     string `json:"name"`
	Crew     string `json:"crew"`
	ThreadID string `json:"threadId"`
	Scope    string `json:"scope"`
	Purpose  string `json:"purpose"`
	Phase    string `json:"phase"`
	Reason   string `json:"reason,omitempty"`
	// Message is the operator's sentence beside the reason, which a refusal uses to say what is on offer.
	Message       string `json:"-"`
	RequesterHash string `json:"-"`
	ApprovalMode  string `json:"approval,omitempty"`
	Moot          string `json:"-"`
	// SubCrew is the independent sub-crew the request formed, which only its own requesting thread may ask.
	SubCrew string `json:"-"`
	// Agents are the Agents the request made.
	Agents  []string `json:"-"`
	Decided bool     `json:"decided"`
	// ConversationID is the conversation the request belongs to.
	ConversationID string `json:"-"`
	// Ended says the conversation ended, which the recruits retire by.
	Ended bool `json:"-"`
}

// RecruitmentStore reads the namespace's Recruitments and records a decision on one.
type RecruitmentStore interface {
	List(ctx context.Context) ([]Recruitment, error)
	Get(ctx context.Context, name string) (Recruitment, error)
	// Decide writes the decision to the status of the request that waits for one. A request that already
	// carries a decision or is not waiting returns ErrRecruitmentDecided.
	Decide(ctx context.Context, name, outcome, approverHash string, at time.Time) error
	// EndConversation records on every Recruitment of the conversation that it ended, so the recruits retire by
	// that state. A conversation with no Recruitment changes nothing.
	EndConversation(ctx context.Context, conversationID string) error
}

// RecruitmentWatcher is a RecruitmentStore that says when one Recruitment changed, so a call waiting on it reads
// its state again at that moment and not after a time. Changes sends once when it begins, so a change between a
// read and the watch is not missed, and again on each change, until ctx ends.
type RecruitmentWatcher interface {
	Changes(ctx context.Context, name string) (<-chan struct{}, error)
}

// WithRecruitments gives the door the namespace's Recruitments. Without it the routes answer 503.
func (h *Handler) WithRecruitments(s RecruitmentStore) *Handler {
	h.recruitments = s
	return h
}

// digestOf is the digest a request and a decision carry in place of a person: the one definition of the bus
// contract, which the runtime computes the same way.
func digestOf(personID string) string { return bus.RequesterDigest(personID) }

// mayDecide says whether the caller may decide the request, by the mode on the record. A check that cannot be
// made is an error, never a yes. An anonymous caller decides nothing.
func (h *Handler) mayDecide(ctx context.Context, caller identity.Caller, rec Recruitment) (bool, error) {
	if caller.Anonymous() {
		return false, nil
	}
	switch rec.ApprovalMode {
	case modeAsker:
		return caller.Principal.ID != "" && digestOf(caller.Principal.ID) == rec.RequesterHash, nil
	case modeAdmin:
		if h.authz == nil || caller.Identity == nil {
			return false, nil
		}
		return h.authz.Allowed(ctx, caller.Identity, authorizationv1.ResourceAttributes{
			Namespace: h.namespace, Verb: verbUpdate, Group: kubemootv1alpha1.GroupVersion.Group,
			Resource: resourceMoots, Name: rec.Moot})
	}
	return false, nil
}

type recruitmentList struct {
	Recruitments []Recruitment `json:"recruitments"`
}

// listRecruitments answers GET /api/v1/recruitments with the requests that wait for a decision the caller may make.
func (h *Handler) listRecruitments(w http.ResponseWriter, r *http.Request) {
	if h.recruitments == nil {
		httpError(w, http.StatusServiceUnavailable, "the door does not know its recruitments")
		return
	}
	all, err := h.recruitments.List(r.Context())
	if err != nil {
		handlerLog.Error(err, "Could not list the recruitments")
		httpError(w, http.StatusServiceUnavailable, "could not read the recruitments")
		return
	}
	out := recruitmentList{Recruitments: []Recruitment{}}
	for _, rec := range all {
		if rec.Phase != phaseNeedsAnswer || rec.Decided {
			continue
		}
		ok, err := h.mayDecide(r.Context(), callerOf(r), rec)
		if err != nil {
			handlerLog.Error(err, "Could not check the caller for a recruitment", "recruitment", rec.Name)
			httpError(w, http.StatusServiceUnavailable, "could not check the caller's access")
			return
		}
		if ok {
			out.Recruitments = append(out.Recruitments, rec)
		}
	}
	sort.Slice(out.Recruitments, func(i, j int) bool { return out.Recruitments[i].Name < out.Recruitments[j].Name })
	writeJSON(w, http.StatusOK, out)
}

type decisionBody struct {
	Outcome string `json:"outcome"`
}

// decideRecruitment answers POST /api/v1/recruitments/{id}/decision with approve or decline. A caller who may not
// decide is told the request is not found, so the route does not reveal which requests exist.
func (h *Handler) decideRecruitment(w http.ResponseWriter, r *http.Request) {
	if h.recruitments == nil {
		httpError(w, http.StatusServiceUnavailable, "the door does not know its recruitments")
		return
	}
	var body decisionBody
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxDecisionBody)).Decode(&body); err != nil {
		httpError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	approve, decline := string(kubemootv1alpha1.RecruitmentApprove), string(kubemootv1alpha1.RecruitmentDecline)
	if body.Outcome != approve && body.Outcome != decline {
		httpError(w, http.StatusBadRequest, "outcome is approve or decline")
		return
	}
	rec, err := h.recruitments.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		h.recruitmentError(w, err)
		return
	}
	caller := callerOf(r)
	ok, err := h.mayDecide(r.Context(), caller, rec)
	switch {
	case err != nil:
		handlerLog.Error(err, "Could not check the caller for a recruitment", "recruitment", rec.Name)
		httpError(w, http.StatusServiceUnavailable, "could not check the caller's access")
		return
	case !ok:
		httpError(w, http.StatusNotFound, "no such recruitment")
		return
	}
	approver := digestOf(caller.Principal.ID)
	if err := h.recruitments.Decide(r.Context(), rec.Name, body.Outcome, approver, h.clock()); err != nil {
		h.recruitmentError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"outcome": body.Outcome})
}

func (h *Handler) recruitmentError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrRecruitmentNotFound):
		httpError(w, http.StatusNotFound, "no such recruitment")
	case errors.Is(err, ErrRecruitmentDecided):
		httpError(w, http.StatusConflict, "the recruitment is not waiting for a decision")
	default:
		handlerLog.Error(err, "Could not reach the recruitments")
		httpError(w, http.StatusServiceUnavailable, "could not read the recruitments")
	}
}

var recruitmentsGVR = schema.GroupVersionResource{Group: "kubemoot.ai", Version: "v1alpha1", Resource: "recruitments"}

// KubeRecruitments reads a namespace's Recruitments from the Kubernetes API.
type KubeRecruitments struct {
	client    dynamic.Interface
	namespace string
}

// NewKubeRecruitments returns a store over the Recruitments of namespace.
func NewKubeRecruitments(client dynamic.Interface, namespace string) *KubeRecruitments {
	return &KubeRecruitments{client: client, namespace: namespace}
}

// List implements RecruitmentStore.
func (k *KubeRecruitments) List(ctx context.Context) ([]Recruitment, error) {
	list, err := k.client.Resource(recruitmentsGVR).Namespace(k.namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	out := make([]Recruitment, 0, len(list.Items))
	for i := range list.Items {
		out = append(out, recruitmentOf(&list.Items[i]))
	}
	return out, nil
}

// Get implements RecruitmentStore.
func (k *KubeRecruitments) Get(ctx context.Context, name string) (Recruitment, error) {
	obj, err := k.client.Resource(recruitmentsGVR).Namespace(k.namespace).Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return Recruitment{}, ErrRecruitmentNotFound
	}
	if err != nil {
		return Recruitment{}, err
	}
	return recruitmentOf(obj), nil
}

// Changes implements RecruitmentWatcher over a watch of the one Recruitment. A watch the API server ends is made
// again, and each new watch sends once.
func (k *KubeRecruitments) Changes(ctx context.Context, name string) (<-chan struct{}, error) {
	return watchWakeups(ctx, func(ctx context.Context) (watch.Interface, error) {
		return k.client.Resource(recruitmentsGVR).Namespace(k.namespace).Watch(ctx,
			metav1.ListOptions{FieldSelector: fields.OneTermEqualSelector("metadata.name", name).String()})
	})
}

// Decide implements RecruitmentStore with a merge patch of the status, held to the version read so two
// deciders cannot both win.
func (k *KubeRecruitments) Decide(ctx context.Context, name, outcome, approverHash string, at time.Time) error {
	obj, err := k.client.Resource(recruitmentsGVR).Namespace(k.namespace).Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return ErrRecruitmentNotFound
	}
	if err != nil {
		return err
	}
	if rec := recruitmentOf(obj); rec.Phase != phaseNeedsAnswer || rec.Decided {
		return ErrRecruitmentDecided
	}
	patch, err := json.Marshal(map[string]any{
		"metadata": map[string]any{"resourceVersion": obj.GetResourceVersion()},
		"status": map[string]any{"decision": map[string]any{
			"outcome": outcome, "approverHash": approverHash, "decidedAt": at.UTC().Format(time.RFC3339)}},
	})
	if err != nil {
		return err
	}
	res := k.client.Resource(recruitmentsGVR).Namespace(k.namespace)
	_, err = res.Patch(ctx, name, types.MergePatchType, patch, metav1.PatchOptions{}, "status")
	if apierrors.IsConflict(err) {
		return ErrRecruitmentDecided
	}
	return err
}

// EndConversation implements RecruitmentStore with a merge patch of each Recruitment's status.
func (k *KubeRecruitments) EndConversation(ctx context.Context, conversationID string) error {
	list, err := k.client.Resource(recruitmentsGVR).Namespace(k.namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return err
	}
	patch := []byte(`{"status":{"conversationEnded":true}}`)
	res := k.client.Resource(recruitmentsGVR).Namespace(k.namespace)
	var errs []error
	for i := range list.Items {
		rec := recruitmentOf(&list.Items[i])
		if rec.ConversationID != conversationID || rec.Ended {
			continue
		}
		_, err := res.Patch(ctx, rec.Name, types.MergePatchType, patch, metav1.PatchOptions{}, "status")
		if !apierrors.IsNotFound(err) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func recruitmentOf(obj *unstructured.Unstructured) Recruitment {
	str := func(path ...string) string { v, _, _ := unstructured.NestedString(obj.Object, path...); return v }
	_, decided, _ := unstructured.NestedMap(obj.Object, "status", "decision")
	agents, _, _ := unstructured.NestedStringSlice(obj.Object, "status", "agents")
	ended, _, _ := unstructured.NestedBool(obj.Object, "status", "conversationEnded")
	return Recruitment{
		Agents: agents, Name: obj.GetName(), Crew: str("spec", "crew"), ThreadID: str("spec", "threadId"),
		Scope:   str("spec", "scope"),
		Purpose: str("spec", "purpose"), Phase: str("status", "phase"),
		Reason: str("status", "reason"), Message: str("status", "message"),
		RequesterHash: str("spec", "requesterHash"), ApprovalMode: str("status", "approval", "mode"),
		Moot: str("status", "approval", "moot"), SubCrew: str("status", "crew"), Decided: decided,
		ConversationID: str("spec", "conversationId"), Ended: ended,
	}
}
