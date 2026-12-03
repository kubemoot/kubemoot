package controller

import (
	"context"

	appsv1 "k8s.io/api/apps/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
)

// The door tests build the door of the Moot of a crew's namespace through these.

// crewDoor is the door that serves the crew: its namespace's Moot's.
func crewDoor(crew *kubemootv1alpha1.Crew) door {
	return mootDoor(&kubemootv1alpha1.Moot{ObjectMeta: metav1.ObjectMeta{Name: kubemootv1alpha1.MootName, Namespace: crew.Namespace}})
}

// doors is the door machinery of a CrewReconciler in a test.
func (r *CrewReconciler) doors() doorReconciler {
	return doorReconciler{Client: r.Client, Scheme: r.Scheme, ConfigCache: r.ConfigCache, NetPol: r.NetPol, Recorder: r.Recorder}
}

func (r *CrewReconciler) buildDeployment(crew *kubemootv1alpha1.Crew) *appsv1.Deployment {
	return r.doors().buildDeployment(crewDoor(crew))
}

func (r *CrewReconciler) gatewayName(crew *kubemootv1alpha1.Crew) string { return crewDoor(crew).name }

func (r *CrewReconciler) rbacName(crew *kubemootv1alpha1.Crew) string {
	return crewDoor(crew).rbacName()
}

func (r *CrewReconciler) buildLabels(crew *kubemootv1alpha1.Crew) map[string]string {
	return crewDoor(crew).labels()
}

func (r *MootReconciler) reconcileHTTPRoute(ctx context.Context, crew *kubemootv1alpha1.Crew) error {
	return r.doors().reconcileHTTPRoute(ctx, crewDoor(crew))
}

// mootWithAccess is a Moot whose door declares the access.
func mootWithAccess(namespace string, access *kubemootv1alpha1.DiscussionAccess) *kubemootv1alpha1.Moot {
	return &kubemootv1alpha1.Moot{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: kubemootv1alpha1.MootName},
		Spec:       kubemootv1alpha1.MootSpec{Door: &kubemootv1alpha1.MootDoor{Access: access}},
	}
}
