package controller

import (
	"context"

	appsv1 "k8s.io/api/apps/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// The tests of a crew's own door (a crew in a namespace with no Moot) build it through these.

func (r *CrewReconciler) buildDeployment(crew *kubemootv1alpha1.Crew) *appsv1.Deployment {
	return r.doors().buildDeployment(crewDoor(crew))
}

func (r *CrewReconciler) reconcileDeployment(ctx context.Context, crew *kubemootv1alpha1.Crew) (*appsv1.Deployment, error) {
	return r.doors().reconcileDeployment(ctx, crewDoor(crew))
}

func (r *CrewReconciler) reconcileService(ctx context.Context, crew *kubemootv1alpha1.Crew) error {
	return r.doors().reconcileService(ctx, crewDoor(crew))
}

func (r *CrewReconciler) reconcileHTTPRoute(ctx context.Context, crew *kubemootv1alpha1.Crew) error {
	return r.doors().reconcileHTTPRoute(ctx, crewDoor(crew))
}

func (r *CrewReconciler) gatewayName(crew *kubemootv1alpha1.Crew) string { return crewDoor(crew).name }

func (r *CrewReconciler) rbacName(crew *kubemootv1alpha1.Crew) string {
	return crewDoor(crew).rbacName()
}

func (r *CrewReconciler) buildLabels(crew *kubemootv1alpha1.Crew) map[string]string {
	return crewDoor(crew).labels()
}

// mootWithAccess is a Moot whose door declares the access.
func mootWithAccess(namespace string, access *kubemootv1alpha1.DiscussionAccess) *kubemootv1alpha1.Moot {
	return &kubemootv1alpha1.Moot{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: kubemootv1alpha1.MootName},
		Spec:       kubemootv1alpha1.MootSpec{Door: &kubemootv1alpha1.MootDoor{Access: access}},
	}
}
