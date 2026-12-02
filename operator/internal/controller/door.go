/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package controller

import (
	"context"
	"fmt"
	"strconv"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	kubemootv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/netpol"
	"github.com/kubemoot/kubemoot/operator/pkg/crewscope"
	"github.com/kubemoot/kubemoot/operator/pkg/identity"
)

// mootDoorGatewayName is the name of a Moot's door: its Deployment, Service, ServiceAccount and
// route. One door serves every crew of the namespace.
const mootDoorGatewayName = "moot-door"

// door is one discussion gateway the operator runs. A namespace with a Moot has one door, the
// Moot's, which serves every crew in it under the Moot's rules. A namespace with no Moot keeps
// today's gateway per crew, run on the built-in defaults: identity required, Kubernetes tokens
// checked, nothing else. Everything that differs between the two is answered here, so the
// builders of the Deployment, Service, route and policies are one set of code.
type door struct {
	namespace string
	// name is the name of the door's Deployment, Service, ServiceAccount and route.
	name string
	// owner owns the door's namespaced objects: the Moot, or the crew whose own door this is.
	owner client.Object
	// moot is the Moot whose door this is, nil for a crew's own door.
	moot *kubemootv1alpha1.Moot
	// crew is the crew a crew's own door serves, nil for a Moot's door.
	crew *kubemootv1alpha1.Crew
}

// mootDoor is the door of a Moot.
func mootDoor(moot *kubemootv1alpha1.Moot) door {
	return door{namespace: moot.Namespace, name: mootDoorGatewayName, owner: moot, moot: moot}
}

// crewDoor is the gateway of a crew in a namespace that has no Moot.
func crewDoor(crew *kubemootv1alpha1.Crew) door {
	return door{namespace: crew.Namespace, name: crewGatewayName(crew), owner: crew, crew: crew}
}

// isMoot reports whether this is a Moot's door.
func (d door) isMoot() bool { return d.moot != nil }

// settings is the door the Moot declares, nil for a crew's own door.
func (d door) settings() *kubemootv1alpha1.MootDoor { return mootDoorOf(d.moot) }

// access is the access rule the door enforces, never nil.
func (d door) access() *kubemootv1alpha1.DiscussionAccess { return d.settings().EffectiveAccess() }

// accounts are the connected accounts the door's namespace declares.
func (d door) accounts() []kubemootv1alpha1.ConnectedAccount {
	if s := d.settings(); s != nil {
		return s.ConnectedAccounts
	}
	return nil
}

// crewRef names the crews the door admits a person to: every crew of the namespace for a Moot's
// door, the one crew for a crew's own.
func (d door) crewRef() identity.CrewRef {
	if d.isMoot() {
		return identity.CrewRef{Namespace: d.namespace, Name: identity.AnyCrew}
	}
	return identity.CrewRef{Namespace: d.namespace, Name: d.crew.Name}
}

// hopAudience is the audience trusted hops sign for.
func (d door) hopAudience() string {
	if d.isMoot() {
		return identity.HopDoorAudience(d.namespace)
	}
	return identity.HopAudience(d.namespace, d.crew.Name)
}

// instance is the value of the instance label, and what a human reads as the door's owner.
func (d door) instance() string {
	if d.isMoot() {
		return kubemootv1alpha1.MootName
	}
	return d.crew.Name
}

// labels are the labels of the door's objects and the selector of its pods.
func (d door) labels() map[string]string {
	labels := map[string]string{
		labelName:      d.name,
		labelInstance:  d.instance(),
		labelManagedBy: managedByValue,
		labelComponent: netpol.ComponentDiscussionGateway,
	}
	if d.isMoot() {
		labels[netpol.LabelMoot] = netpol.MootDoorValue
	} else {
		labels[labelCrew] = d.crew.Name
	}
	return labels
}

// netpolCrew is the crew name the door's network policies select its pods by: empty for a Moot's
// door, which has its own selector.
func (d door) netpolCrew() string {
	if d.isMoot() {
		return ""
	}
	return d.crew.Name
}

// rbacName is the name of the door's cluster-scoped RBAC objects.
func (d door) rbacName() string {
	if d.isMoot() {
		return "moot-" + d.namespace + "-door"
	}
	return crewscope.Scope{Namespace: d.namespace, Crew: d.crew.Name}.ClusterRBACName()
}

// keepsTokens reports whether the door keeps people's tokens for the turn.
func (d door) keepsTokens() bool { return passesTokens(d.access()) }

// leasesAccounts reports whether the door declares connected accounts, so it leases a person's
// token for them to the tool gateway.
func (d door) leasesAccounts() bool { return len(d.accounts()) > 0 }

// leases reports whether the door answers the tool gateway's lease.
func (d door) leases() bool { return d.keepsTokens() || d.leasesAccounts() }

// brokerURL is the address of the door's lease port, on its Service.
func (d door) brokerURL() string {
	return "http://" + d.name + "." + d.namespace + ".svc:" + strconv.Itoa(int(netpol.DiscussionGatewayLeasePort))
}

// resources are the resource requirements of the door's pod.
func (d door) resources() corev1.ResourceRequirements {
	switch {
	case d.isMoot() && d.settings() != nil && d.settings().Resources != nil:
		return *d.settings().Resources
	case !d.isMoot() && d.crew.Spec.Discussion != nil && d.crew.Spec.Discussion.Resources != nil:
		return *d.crew.Spec.Discussion.Resources
	}
	return defaultGatewayResources()
}

// allowedIngress are the namespaces that may reach the door besides the trusted ones.
func (d door) allowedIngress() []metav1.LabelSelector {
	if s := d.settings(); s != nil && s.Network != nil {
		return s.Network.AllowedIngress
	}
	return nil
}

// endpoint is the address clients reach the door at, which a Crew's status.discussionEndpoint
// shows: the crew's path on the shared Gateway when the install has one, else the door's Service.
func (d door) endpoint(gatewayHostname string, crew *kubemootv1alpha1.Crew) string {
	if gatewayHostname != "" {
		return "https://" + gatewayHostname + scopeOf(crew).RoutePathPrefix()
	}
	return d.address()
}

// address is the in-cluster address of the door's Service.
func (d door) address() string {
	return fmt.Sprintf("http://%s.%s.svc.cluster.local", d.name, d.namespace)
}

// mootOf returns the Moot of a namespace, nil when it has none: such a namespace runs on the
// built-in defaults. A Moot being deleted counts as none, so its crews take their own doors
// back as soon as its cleanup has begun. An error means the read failed, which the caller
// retries and never treats as "no Moot": a failed read must not open or close a door.
func mootOf(ctx context.Context, c client.Reader, namespace string) (*kubemootv1alpha1.Moot, error) {
	moot := &kubemootv1alpha1.Moot{}
	err := c.Get(ctx, types.NamespacedName{Namespace: namespace, Name: kubemootv1alpha1.MootName}, moot)
	switch {
	case apierrors.IsNotFound(err):
		return nil, nil
	case err != nil:
		return nil, err
	case !moot.DeletionTimestamp.IsZero():
		return nil, nil
	}
	return moot, nil
}

// mootAccounts are the connected accounts a Moot declares, none for a nil Moot.
func mootAccounts(moot *kubemootv1alpha1.Moot) []kubemootv1alpha1.ConnectedAccount {
	if door := mootDoorOf(moot); door != nil {
		return door.ConnectedAccounts
	}
	return nil
}

// setCondition records a condition on the door's owner: the Moot for a Moot's door, the crew for a
// crew's own.
func (d door) setCondition(conditionType string, status metav1.ConditionStatus, reason, message string) {
	if d.isMoot() {
		setMootCondition(d.moot, conditionType, status, reason, message)
		return
	}
	setCrewCondition(d.crew, conditionType, status, reason, message)
}

// removeCondition drops a condition from the door's owner.
func (d door) removeCondition(conditionType string) {
	if d.isMoot() {
		meta.RemoveStatusCondition(&d.moot.Status.Conditions, conditionType)
		return
	}
	meta.RemoveStatusCondition(&d.crew.Status.Conditions, conditionType)
}

// doorHost is the name of the Service that serves the crew: the Moot's door when the namespace has a
// Moot, else the crew's own gateway. A failed read is an error and never a guess: asking the wrong
// door would send a question to a gateway that does not exist.
func doorHost(ctx context.Context, c client.Reader, namespace, crew string) (string, error) {
	moot, err := mootOf(ctx, c, namespace)
	if err != nil {
		return "", err
	}
	if moot != nil {
		return mootDoorGatewayName, nil
	}
	return crew + "-discussion", nil
}
