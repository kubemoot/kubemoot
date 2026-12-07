package controller

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	aiv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/pkg/mootstore"
)

// scopedStore stands in for the Moot store's scope handling: facts live under a scope named by its kind,
// its owner and its ref, and an erase removes exactly the scope it names. It keeps every erase it was asked.
type scopedStore struct {
	mu     sync.Mutex
	facts  map[string][]string
	erased []string
}

func (s *scopedStore) put(scope, fact string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.facts[scope] = append(s.facts[scope], fact)
}

func (s *scopedStore) at(scope string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.facts[scope]...)
}

func (s *scopedStore) handler(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Scope struct{ Scope, Ref, Crew string } `json:"scope"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	key := body.Scope.Scope + "/" + body.Scope.Crew + "/" + body.Scope.Ref
	if body.Scope.Scope == defaultResourceType {
		key = "crew//" + body.Scope.Ref
	}
	s.mu.Lock()
	s.erased = append(s.erased, key)
	delete(s.facts, key)
	s.mu.Unlock()
	_, _ = w.Write([]byte(`{"facts":1}`))
}

var _ = Describe("A fitness suite and the crew's live memory", func() {
	const (
		namespace = "default"
		crew      = "isolation-crew"
		suiteName = "isolation-suite"
	)
	ctx := context.Background()

	It("leaves a fact the crew already holds in place, and erases only the trial's own scope", func() {
		store := &scopedStore{facts: map[string][]string{}}
		srv := httptest.NewServer(http.HandlerFunc(store.handler))
		DeferCleanup(srv.Close)
		token := filepath.Join(GinkgoT().TempDir(), "token")
		Expect(os.WriteFile(token, []byte("operator-token\n"), 0o600)).To(Succeed())
		purger := mootstore.New(srv.URL, namespace, token)
		fixed := func(string) MemoryPurger { return purger }

		// The crew holds a fact people added.
		store.put("crew//"+crew, "the registry is slow on mondays")

		suite := &aiv1alpha1.CrewFitnessSuite{
			ObjectMeta: metav1.ObjectMeta{Name: suiteName, Namespace: namespace},
			Spec: aiv1alpha1.CrewFitnessSuiteSpec{
				CrewRef: crew, Iterations: 2, SkipToolSmoke: true,
				Scripts: []aiv1alpha1.SuiteScript{{TestRef: "a", TestContent: testScriptContent}},
			},
		}
		Expect(k8sClient.Create(ctx, suite)).To(Succeed())
		DeferCleanup(func() { _ = k8sClient.Delete(ctx, suite) })
		suite.Status.RunID = "e2e0a1b2"
		suiteR := &CrewFitnessSuiteReconciler{Client: k8sClient, Scheme: k8sClient.Scheme(), MemoryStore: fixed}
		cfR := &CrewFitnessReconciler{Client: k8sClient, Scheme: k8sClient.Scheme(), ConfigCache: NewConfigCache(), MemoryStore: fixed}

		var finished []aiv1alpha1.CrewFitness
		for iteration := int32(1); iteration <= 2; iteration++ {
			By("scheduling a trial under the default PerTrial isolation with purgeMemory on")
			Expect(suiteR.scheduleBatch(ctx, suite, finished, 0)).To(Succeed())
			name := iterationCRName(suite.Status.RunID, 0, iteration)
			cf := &aiv1alpha1.CrewFitness{}
			Expect(k8sClient.Get(ctx, types.NamespacedName{Name: name, Namespace: namespace}, cf)).To(Succeed())
			Expect(cf.Annotations).NotTo(HaveKey(trialScopeAnnotation), "the trial runs in the scope named by its CrewFitness")

			By("holding the trial's memory scope, which the crew's agents then write to")
			Expect(cfR.holdTrialMemory(ctx, cf)).To(Succeed())
			Expect(k8sClient.Get(ctx, types.NamespacedName{Name: name, Namespace: namespace}, cf)).To(Succeed())
			Expect(controllerutil.ContainsFinalizer(cf, crewFitnessTrialFinalizer)).To(BeTrue())
			trial := "trial/" + crew + "/" + name
			store.put(trial, "a fact this trial learned")

			By("ending the trial")
			cf.Status.Phase = aiv1alpha1.CrewFitnessPhasePassed
			Expect(k8sClient.Status().Update(ctx, cf)).To(Succeed())
			_, err := cfR.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: name, Namespace: namespace}})
			Expect(err).NotTo(HaveOccurred())
			Expect(store.at(trial)).To(BeEmpty(), "the trial's scope is erased when the trial ends")
			Expect(store.at("crew//" + crew)).To(Equal([]string{"the registry is slow on mondays"}))

			By("deleting the finished CrewFitness, which finds nothing left to erase")
			Expect(k8sClient.Get(ctx, types.NamespacedName{Name: name, Namespace: namespace}, cf)).To(Succeed())
			Expect(controllerutil.ContainsFinalizer(cf, crewFitnessTrialFinalizer)).To(BeFalse())
			finished = append(finished, *cf)
			Expect(k8sClient.Delete(ctx, cf)).To(Succeed())
			Eventually(func() bool {
				return apierrors.IsNotFound(k8sClient.Get(ctx, types.NamespacedName{Name: name, Namespace: namespace}, cf))
			}).Should(BeTrue())
		}

		Expect(store.at("crew//"+crew)).To(Equal([]string{"the registry is slow on mondays"}),
			"a PerTrial suite leaves the crew's own fact in place")
		store.mu.Lock()
		defer store.mu.Unlock()
		for _, key := range store.erased {
			Expect(key).To(HavePrefix("trial/"+crew+"/"), "every erase named a trial scope, never the crew's or the Moot's")
		}
		Expect(store.erased).NotTo(BeEmpty())
	})
})
