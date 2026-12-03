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
	"github.com/kubemoot/kubemoot/operator/pkg/identity"
)

// mootDoorGatewayName is the name of a Moot's door: its Deployment, Service, ServiceAccount and
// route. One door serves every crew of the namespace.
const mootDoorGatewayName = "moot-door"

// door is the discussion gateway the operator runs for a Moot: its one door, which serves every crew
// of the namespace under the Moot's rules. Every namespace with a crew has a Moot, so there is no other
// kind of door. It carries what the builders of the Deployment, Service, route and policies read.
type door struct {
	namespace string
	// name is the name of the door's Deployment, Service, ServiceAccount and route.
	name string
	// owner owns the door's namespaced objects: the Moot.
	owner client.Object
	// moot is the Moot whose door this is.
	moot *kubemootv1alpha1.Moot
}

// mootDoor is the door of a Moot.
func mootDoor(moot *kubemootv1alpha1.Moot) door {
	return door{namespace: moot.Namespace, name: mootDoorGatewayName, owner: moot, moot: moot}
}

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

// crewRef names the crews the door admits a person to: every crew of the namespace.
func (d door) crewRef() identity.CrewRef {
	return identity.CrewRef{Namespace: d.namespace, Name: identity.AnyCrew}
}

// hopAudience is the audience trusted hops sign for.
func (d door) hopAudience() string { return identity.HopDoorAudience(d.namespace) }

// instance is the value of the instance label, and what a human reads as the door's owner.
func (d door) instance() string { return kubemootv1alpha1.MootName }

// labels are the labels of the door's objects and the selector of its pods.
func (d door) labels() map[string]string {
	labels := map[string]string{
		labelName:        d.name,
		labelInstance:    d.instance(),
		labelManagedBy:   managedByValue,
		labelComponent:   netpol.ComponentDiscussionGateway,
		netpol.LabelMoot: netpol.MootDoorValue,
	}
	return labels
}

// rbacName is the name of the door's cluster-scoped RBAC objects.
func (d door) rbacName() string { return "moot-" + d.namespace + "-door" }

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
	if d.settings() != nil && d.settings().Resources != nil {
		return *d.settings().Resources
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

// mootOf returns the Moot of a namespace, nil when it has none yet: the Crew reconciler makes the
// default one when a Crew appears. A Moot being deleted is still the Moot, serving its crews until the
// last one has gone. An error means the read failed, which the caller retries and never treats as "no
// Moot".
func mootOf(ctx context.Context, c client.Reader, namespace string) (*kubemootv1alpha1.Moot, error) {
	moot := &kubemootv1alpha1.Moot{}
	err := c.Get(ctx, types.NamespacedName{Namespace: namespace, Name: kubemootv1alpha1.MootName}, moot)
	switch {
	case apierrors.IsNotFound(err):
		return nil, nil
	case err != nil:
		return nil, err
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

// setCondition records a condition on the Moot.
func (d door) setCondition(conditionType string, status metav1.ConditionStatus, reason, message string) {
	setMootCondition(d.moot, conditionType, status, reason, message)
}

// removeCondition drops a condition from the Moot.
func (d door) removeCondition(conditionType string) {
	meta.RemoveStatusCondition(&d.moot.Status.Conditions, conditionType)
}
